package replay

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"sync/atomic"
	"unicode/utf8"

	"github.com/skosovsky/evaly"
)

// Loader reads only the authenticated tenant's artifacts. Permit runs before
// any projection read. A false decision with nil error means policy denial.
type Loader[I, O, R any] struct {
	Tenant    string
	Store     evaly.ArtifactStore
	Input     evaly.Codec[I]
	Output    evaly.Codec[O]
	Reference evaly.Codec[R]
	Permit    func(context.Context, Binding) (bool, error)
}

type input[I, O, R any] struct {
	binding Binding
	parent  string
	saved   evaly.SavedView[I, O, R]
	skip    string
}

type batchState[I, O, R any] struct {
	used    atomic.Bool
	source  string
	rows    []input[I, O, R]
	graders []evaly.Grader[I, O, R]
	plan    []evaly.GraderRevision
}

// Batch owns a single-use snapshot. Copies share the execution guard.
type Batch[I, O, R any] struct{ state *batchState[I, O, R] }

func (l Loader[I, O, R]) open(
	ctx context.Context,
	s Source,
	trusted string,
) ([2]evaly.Experiment, [2]evaly.ExperimentManifest, error) {
	var runs [2]evaly.Experiment
	var manifests [2]evaly.ExperimentManifest
	if !valid(l.Tenant) || s.Version != 1 || s.Tenant != l.Tenant || trusted == "" || s.Pin() != trusted {
		return runs, manifests, evaly.ErrConflict
	}
	for i, side := range []Side{s.Baseline, s.Candidate} {
		if err := ctx.Err(); err != nil {
			return runs, manifests, err
		}
		x, err := evaly.LoadExperiment(ctx, l.Store, side.Run)
		if err != nil {
			return runs, manifests, err
		}
		record := x.Record()
		if err = verifySide(l.Tenant, side, record); err != nil {
			return runs, manifests, err
		}
		runs[i], manifests[i] = x, record.Manifest
	}
	return runs, manifests, evaly.ValidateReplayPair(runs[0], runs[1])
}

func (l Loader[I, O, R]) verify(v evaly.SavedView[I, O, R], b Binding, m evaly.ExperimentManifest) error {
	r := v.Record()
	if r.Revision != b.View || r.Projection != b.Projection || r.OutputCodec != m.OutputCodec || r.Case.ID != b.Case ||
		r.Case.Revision != b.CaseRevision || r.Evidence.Revision != b.Evidence || r.Evidence.Policy != m.CapturePolicy ||
		!correlated(r.Evidence, Correlation(l.Tenant, b.Run, b.Trial)) {
		return evaly.ErrConflict
	}
	view, err := v.View()
	if err != nil {
		return err
	}
	dataset, err := (evaly.DatasetDraft[I, R]{Selection: m.Selection, Cases: []evaly.Case[I, R]{view.Case}, ParentRevision: ""}).Seal(
		l.Input,
		l.Reference,
	)
	if err != nil {
		return err
	}
	if dataset.Record().Cases[0].Revision != b.CaseRevision {
		return evaly.ErrConflict
	}
	return nil
}

func (l Loader[I, O, R]) load(ctx context.Context, row *input[I, O, R], m evaly.ExperimentManifest) error {
	b := row.binding
	if b.ViewID == "" {
		row.skip = unbound
		return nil
	}
	ok, err := l.Permit(ctx, b)
	if err != nil {
		return err
	}
	if !ok {
		row.skip = "forbidden"
		return nil
	}
	reader := &projectionReader{l.Store, false}
	v, err := evaly.LoadSavedView(ctx, reader, b.ViewID, l.Input, l.Output, l.Reference)
	if reader.missing {
		row.skip = "deleted"
		return nil
	}
	if err != nil {
		return err
	}
	if err = l.verify(v, b, m); err != nil {
		return err
	}
	row.saved = v
	return nil
}

func freeze(s Source) Source {
	s.Baseline.Rows = slices.Clone(s.Baseline.Rows)
	s.Candidate.Rows = slices.Clone(s.Candidate.Rows)
	return s
}

func planFor[I, O, R any](graders []evaly.Grader[I, O, R]) ([]evaly.GraderRevision, error) {
	var plan []evaly.GraderRevision
	for _, g := range graders {
		if err := evaly.ValidatePort(g); err != nil {
			return nil, err
		}
		plan = append(plan, g.Revision())
	}
	return plan, validatePlan(plan)
}

// Prepare checks the full source against a separately trusted catalog pin.
// No grader runs until both sides have passed. Codecs must be deterministic.
func (l Loader[I, O, R]) Prepare(
	ctx context.Context,
	s Source,
	trusted string,
	graders []evaly.Grader[I, O, R],
) (Batch[I, O, R], error) {
	s = freeze(s)
	state := new(batchState[I, O, R])
	state.source = trusted
	state.graders = slices.Clone(graders)
	plan, err := planFor(state.graders)
	if err != nil {
		return Batch[I, O, R]{}, err
	}
	state.plan = plan
	if l.Permit == nil || evaly.ValidatePort(l.Input) != nil || evaly.ValidatePort(l.Output) != nil ||
		evaly.ValidatePort(l.Reference) != nil {
		return Batch[I, O, R]{}, evaly.ErrInvalid
	}
	for _, id := range []evaly.CodecIdentity{l.Input.Identity(), l.Output.Identity(), l.Reference.Identity()} {
		if err = evaly.ValidateCodecIdentity(id); err != nil {
			return Batch[I, O, R]{}, err
		}
	}
	_, manifests, err := l.open(ctx, s, trusted)
	if err != nil {
		return Batch[I, O, R]{}, err
	}
	if l.Output.Identity() != manifests[0].OutputCodec || originalPlan(plan, manifests) {
		return Batch[I, O, R]{}, evaly.ErrConflict
	}
	for i, side := range []Side{s.Baseline, s.Candidate} {
		m := manifests[i]
		for _, binding := range side.Rows {
			if err = ctx.Err(); err != nil {
				return Batch[I, O, R]{}, err
			}
			var row input[I, O, R]
			row.binding, row.parent = binding, side.Revision
			if err = l.load(ctx, &row, m); err != nil {
				return Batch[I, O, R]{}, err
			}
			state.rows = append(state.rows, row)
		}
	}
	if err = ctx.Err(); err != nil {
		return Batch[I, O, R]{}, err
	}
	return Batch[I, O, R]{state}, nil
}

// Only the artifact read can report deletion. A codec may independently
// fail with [fs.ErrNotExist] while reading its own configuration.
type projectionReader struct {
	evaly.ArtifactStore

	missing bool
}

func (r *projectionReader) Get(ctx context.Context, id string) (evaly.Envelope, error) {
	e, err := r.ArtifactStore.Get(ctx, id)
	r.missing = absent(err)
	return e, err
}

func validatePlan(plan []evaly.GraderRevision) error {
	for _, g := range plan {
		for _, field := range []string{g.ID, g.Implementation, g.Rubric, g.Model, g.Prompt, g.Configuration} {
			if !utf8.ValidString(field) {
				return evaly.ErrInvalid
			}
		}
	}
	return evaly.ValidateGraderRevisions(plan)
}

// A multi-error may also carry an independent read failure. Only accept a
// single error chain ending in absence, including FileStore's path error.
func absent(err error) bool {
	for err != nil {
		if _, joined := err.(interface{ Unwrap() []error }); joined {
			return false
		}
		next := errors.Unwrap(err)
		if next == nil {
			return errors.Is(err, fs.ErrNotExist)
		}
		err = next
	}
	return false
}

func originalPlan(plan []evaly.GraderRevision, manifests [2]evaly.ExperimentManifest) bool {
	return slices.Equal(plan, manifests[0].Graders) || slices.Equal(plan, manifests[1].Graders)
}
