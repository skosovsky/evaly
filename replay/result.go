package replay

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/skosovsky/evaly"
)

// Row is a reference to a new immutable assessment or an explicit omission.
type Row struct {
	Binding            Binding
	ID, Revision, Skip string
}

// Result references a pinned source. Its rows follow baseline then candidate.
type Result struct {
	Version     int
	Source, Job string
	Planned     []evaly.GraderRevision
	Rows        []Row
}

// Pin identifies the exact result in the host catalog after successful scoring.
func (r Result) Pin() string { return pin(r) }

func resultID(source, job string, b Binding) string {
	return "assessment-" + pin([]string{source, job, b.Run, b.Trial})
}

func check(a evaly.Assessment, plan []evaly.GraderRevision, source string, b Binding) error {
	if err := evaly.ValidateAssessment(a); err != nil {
		return err
	}
	if a.Source != source || a.Parent != b.Trial || a.View != b.View || a.Mode != "rescore" ||
		!slices.Equal(plan, a.Planned) {
		return evaly.ErrConflict
	}
	for i, g := range a.Grades {
		if g.Revision != plan[i] {
			return evaly.ErrConflict
		}
	}
	for i, g := range a.Skipped {
		if g.Revision != plan[len(a.Grades)+i] || g.Reason != a.StopReason {
			return evaly.ErrConflict
		}
	}
	return nil
}

const writeTimeout = 5 * time.Second

func save(ctx context.Context, out evaly.ArtifactStore, id string, a evaly.Assessment) error {
	env, err := evaly.NewEnvelope("assessment", id, a)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	return out.Put(bounded, env)
}

func (s *batchState[I, O, R]) score(
	ctx context.Context,
	out evaly.ArtifactStore,
	job string,
	in input[I, O, R],
) (Row, error) {
	row := Row{in.binding, "", "", in.skip}
	if row.Skip != "" {
		return row, nil
	}
	select {
	case <-ctx.Done():
		row.Skip = cancelled
		return row, nil
	default:
	}
	plan, err := planFor(s.graders)
	if err != nil || !slices.Equal(plan, s.plan) {
		return row, evaly.ErrConflict
	}
	checked := make([]evaly.Grader[I, O, R], len(s.graders))
	for i, g := range s.graders {
		checked[i] = checkedGrader[I, O, R]{g, s.plan[i]}
	}
	a, err := evaly.Rescore(ctx, in.saved, checked, in.parent, in.binding.Trial, "rescore")
	if err != nil {
		return row, err
	}
	if err = check(a, s.plan, in.parent, in.binding); err != nil {
		return row, err
	}
	row.ID, row.Revision = resultID(s.source, job, in.binding), a.Revision
	return row, save(ctx, out, row.ID, a)
}

// Score performs at most one pass. The host must allocate job exactly once.
// Cancellation preserves the partial assessment and marks remaining work.
// A persistence error leaves no publishable result, and must not trigger replay.
func (b Batch[I, O, R]) Score(ctx context.Context, job string, out evaly.ArtifactStore) (Result, error) {
	s := b.state
	if s == nil || !valid(job) || evaly.ValidatePort(out) != nil {
		return Result{}, evaly.ErrInvalid
	}
	if !s.used.CompareAndSwap(false, true) {
		return Result{}, evaly.ErrClosed
	}
	r := Result{1, s.source, job, slices.Clone(s.plan), make([]Row, 0, len(s.rows))}
	for _, in := range s.rows {
		row, err := s.score(ctx, out, job, in)
		if err != nil {
			return Result{}, err
		}
		r.Rows = append(r.Rows, row)
	}
	return r, nil
}

// Report is a verified in-memory snapshot. Assessments are keyed by Row.ID.
type Report struct {
	Baseline, Candidate evaly.Experiment
	Index               Result
	Assessments         map[string]evaly.Assessment
}

func checkRow(row Row, b Binding, r Result) error {
	if row.Binding != b {
		return evaly.ErrConflict
	}
	if row.Skip != "" {
		if row.ID != "" || row.Revision != "" || (row.Skip == unbound) != (b.ViewID == "") {
			return evaly.ErrConflict
		}
		switch row.Skip {
		case "deleted", "forbidden", unbound, cancelled:
			return nil
		default:
			return evaly.ErrUnsupported
		}
	}
	if b.ViewID == "" || row.ID != resultID(r.Source, r.Job, b) || row.Revision == "" {
		return evaly.ErrConflict
	}
	return nil
}

func readAssessment(
	ctx context.Context,
	out evaly.ArtifactStore,
	row Row,
	plan []evaly.GraderRevision,
	source string,
) (evaly.Assessment, error) {
	env, err := out.Get(ctx, row.ID)
	if err != nil {
		return evaly.Assessment{}, err
	}
	if err = evaly.ValidateEnvelope(env); err != nil {
		return evaly.Assessment{}, err
	}
	if env.Kind != "assessment" || env.ID != row.ID {
		return evaly.Assessment{}, evaly.ErrConflict
	}
	a, err := evaly.DecodeWire[evaly.Assessment](env.Data)
	if err != nil {
		return evaly.Assessment{}, err
	}
	if a.Revision != row.Revision {
		return evaly.Assessment{}, evaly.ErrConflict
	}
	return a, check(a, plan, source, row.Binding)
}

func restoreRows(
	ctx context.Context,
	s Source,
	r Result,
	out evaly.ArtifactStore,
) (map[string]evaly.Assessment, error) {
	assessments := make(map[string]evaly.Assessment)
	i := 0
	stopped := false
	for _, side := range []Side{s.Baseline, s.Candidate} {
		for _, b := range side.Rows {
			row := r.Rows[i]
			i++
			if err := checkRow(row, b, r); err != nil {
				return nil, err
			}
			if row.Skip != "" {
				stopped = stopped || row.Skip == cancelled
				continue
			}
			if stopped {
				return nil, evaly.ErrConflict
			}
			a, err := readAssessment(ctx, out, row, r.Planned, side.Revision)
			if err != nil {
				return nil, err
			}
			stopped = a.StopReason == "context_cancelled"
			assessments[row.ID] = a
		}
	}
	return assessments, nil
}

// Restore validates both inventories, without requiring continued view retention.
// Supply both pins from the authenticated tenant's catalog.
func (l Loader[I, O, R]) Restore(
	ctx context.Context,
	s Source,
	sourcePin string,
	r Result,
	resultPin string,
	out evaly.ArtifactStore,
) (Report, error) {
	s = freeze(s)
	r.Rows = slices.Clone(r.Rows)
	r.Planned = slices.Clone(r.Planned)
	count := len(s.Baseline.Rows) + len(s.Candidate.Rows)
	if r.Version != 1 || !valid(r.Job) || r.Source != sourcePin || resultPin == "" || r.Pin() != resultPin ||
		len(r.Rows) != count || validatePlan(r.Planned) != nil || evaly.ValidatePort(out) != nil {
		return Report{}, evaly.ErrConflict
	}
	runs, manifests, err := l.open(ctx, s, sourcePin)
	if err != nil {
		return Report{}, err
	}
	if slices.Equal(r.Planned, manifests[0].Graders) {
		return Report{}, evaly.ErrConflict
	}
	assessments, err := restoreRows(ctx, s, r, out)
	if err != nil {
		return Report{}, err
	}
	return Report{runs[0], runs[1], r, assessments}, nil
}

const (
	unbound   = "unbound"
	cancelled = "cancelled"
)

// Freeze the planned identity during Rescore. Reject text before JSON can
// replace invalid bytes and collapse two distinct metric or assertion names.
// Assess retains usage when it converts a callback error to GraderError.
type checkedGrader[I, O, R any] struct {
	grader   evaly.Grader[I, O, R]
	revision evaly.GraderRevision
}

func (g checkedGrader[I, O, R]) Revision() evaly.GraderRevision { return g.revision }

func (g checkedGrader[I, O, R]) Grade(ctx context.Context, v evaly.View[I, O, R]) (evaly.Grade, error) {
	if g.grader.Revision() != g.revision {
		var skipped evaly.Grade
		skipped.Usage.Known = true
		return skipped, evaly.ErrConflict
	}
	result, err := g.grader.Grade(ctx, v)
	if err == nil && (!portableText(result) || g.grader.Revision() != g.revision) {
		err = evaly.ErrInvalid
	}
	return result, err
}

func portableText(g evaly.Grade) bool {
	for _, a := range g.Assertions {
		if !utf8.ValidString(a.Name) || !utf8.ValidString(a.Reason) {
			return false
		}
	}
	for _, m := range g.Metrics {
		if !utf8.ValidString(m.Name) || !utf8.ValidString(m.Unit) || !utf8.ValidString(m.ScaleRevision) {
			return false
		}
	}
	for _, reason := range g.Reasons {
		if !utf8.ValidString(reason) {
			return false
		}
	}
	return true
}
