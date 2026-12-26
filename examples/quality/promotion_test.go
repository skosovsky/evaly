package quality_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"time"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/observation"
)

// The source stays in trusted host storage. Only period is reusable as input.
type period struct {
	Month string `json:"month"`
	Sheet string `json:"sheet"`
}

type followUp struct {
	Period  period              `json:"period"`
	Impact  int64               `json:"impact"`
	Trace   string              `json:"trace"`
	Details []map[string]string `json:"details"`
}

type incident struct {
	project string
	event   observation.Record
	saved   evaly.SavedView[int, followUp, int]
}

type corpus = evaly.Dataset[period, int64]
type draft = evaly.DatasetDraft[period, int64]
type item = evaly.Case[period, int64]

func periodCodec() evaly.JSONCodec[period] {
	return evaly.JSONCodec[period]{ID: "period", Version: "1"}
}
func moneyCodec() evaly.JSONCodec[int64] { return evaly.JSONCodec[int64]{ID: "kopecks", Version: "1"} }
func caseCodec() evaly.JSONCodec[int]    { return evaly.JSONCodec[int]{ID: "index", Version: "1"} }
func reportCodec() evaly.JSONCodec[followUp] {
	return evaly.JSONCodec[followUp]{ID: "follow-up", Version: "1"}
}

func sampling() observation.Sampling {
	p := .5
	return observation.Sampling{
		Rule:         "channels-v1",
		Reason:       "audit",
		Population:   "finance",
		Window:       "2026-10",
		Probability:  &p,
		OutcomeDelay: time.Hour,
	}
}

// All identities and counts come from the host's trusted manifest, never from a page.
type query struct {
	Project, Version                                 string
	Limit, Total                                     int
	Input, Output, Reference, NewInput, NewReference evaly.CodecIdentity
}

func sourceQuery() query {
	return query{Project: "finance", Version: "october-v1", Limit: 1, Total: 3,
		Input: caseCodec().Identity(), Output: reportCodec().Identity(), Reference: caseCodec().Identity(),
		NewInput: periodCodec().Identity(), NewReference: moneyCodec().Identity()}
}

type page struct {
	bound  query
	offset int
	rows   []incident
}

type readPage func(context.Context, query, int) (page, error)
type permit struct{ project, revision string }
type selection struct {
	Report    string  `json:"report"`
	Direction string  `json:"direction"`
	Threshold float64 `json:"threshold"`
}

type source struct {
	parent              string
	baseline, candidate evaly.Experiment
	report              evaly.Comparison
	filter              selection
	permitted           map[string]permit
}

func (s source) losses() (map[evaly.CaseIdentity]bool, error) {
	c, f := s.report, s.filter
	if c.Revision != f.Report || c.Objective.Direction != f.Direction || !c.MatchedMeansAvailable ||
		c.Verdict == evaly.GateInvalid ||
		!(f.Threshold > 0) ||
		math.IsInf(f.Threshold, 0) {
		return nil, evaly.ErrInvalid
	}
	if err := c.ValidateExperiments(s.baseline, s.candidate); err != nil {
		return nil, err
	}
	delta := map[string]float64{}
	for _, pair := range c.Pairs {
		delta[pair.CaseID] = pair.Difference
	}
	selected := map[evaly.CaseIdentity]bool{}
	for _, id := range s.candidate.Record().Manifest.Cases {
		change, ok := delta[id.ID]
		if f.Direction == "higher" {
			change = -change
		}
		selected[id] = ok && change >= f.Threshold
	}
	return selected, nil
}

var errDenied = errors.New("observation not approved for this project")

func (s source) authorized(q query, r incident) error {
	p, ok := s.permitted[r.event.ID]
	if !ok || p.project != q.Project || r.project != q.Project || p.revision == "" || p.revision != r.event.Revision {
		return errDenied
	}
	v := r.saved.Record()
	if v.Revision == "" || r.event.View != v.Revision || v.Projection != "finance-local-v1" ||
		v.InputCodec != q.Input || v.OutputCodec != q.Output || v.ReferenceCodec != q.Reference {
		return evaly.ErrConflict
	}
	bound, err := observation.New(r.event.ID, r.event.Parent, sampling(), r.saved)
	if err != nil || !reflect.DeepEqual(bound.Record(), r.event) {
		return evaly.ErrConflict
	}
	return nil
}

type counts struct{ permitted, excluded, duplicates, confirmed int }
type collection struct {
	filter  selection
	pending draft
	seen    map[period]string
	stats   counts
	frozen  string
}

func (p page) valid(q query, offset int) bool {
	return p.bound == q && p.offset == offset && len(p.rows) > 0 && len(p.rows) <= min(q.Limit, q.Total-offset)
}

func (s source) collect(ctx context.Context, old corpus, read readPage) (collection, error) {
	if s.parent == "" || s.parent != old.Revision() || len(s.permitted) == 0 {
		return collection{}, errDenied
	}
	selected, err := s.losses()
	if err != nil {
		return collection{}, err
	}
	q := sourceQuery()
	out := collection{filter: s.filter,
		pending: draft{Selection: "finance-reviewed-v1", ParentRevision: old.Revision()},
		seen:    map[period]string{},
	}
	for offset := 0; offset < q.Total; {
		if err = ctx.Err(); err != nil {
			return collection{}, err
		}
		part, e := read(ctx, q, offset)
		if e != nil {
			return collection{}, e
		}
		if !part.valid(q, offset) {
			return collection{}, evaly.ErrConflict
		}
		if err = s.appendPage(ctx, &out, part, q, selected); err != nil {
			return collection{}, err
		}
		offset += len(part.rows)
	}
	if err = ctx.Err(); err != nil {
		return collection{}, err
	}
	raw, err := json.Marshal(out.pending)
	if err != nil {
		return collection{}, err
	}
	out.frozen = string(raw)
	return out, nil
}

func (c *collection) add(r incident, q query, selected map[evaly.CaseIdentity]bool, f selection) error {
	record := r.saved.Record()
	eligible, ok := selected[evaly.CaseIdentity{ID: record.Case.ID, Revision: record.Case.Revision}]
	if !ok {
		return evaly.ErrConflict
	}
	c.stats.permitted++
	if !eligible {
		c.stats.excluded++
		return nil
	}
	v, err := r.saved.View()
	if err != nil {
		return err
	}
	key := v.Output.Period
	if key.Month != "2026-10" || key.Sheet != "r3" {
		return evaly.ErrInvalid
	}
	if prev, exists := c.seen[key]; exists {
		if prev != r.event.Revision {
			return evaly.ErrConflict
		}
		c.stats.duplicates++
		return nil
	}
	c.seen[key] = r.event.Revision
	// No raw event, prior label, provider fields or model output are copied.
	sample, err := json.Marshal(r.event.Sampling)
	if err != nil {
		return err
	}
	rules, err := json.Marshal(f)
	if err != nil {
		return err
	}
	c.pending.Cases = append(c.pending.Cases, item{
		ID:    "wages:" + key.Month + ":" + key.Sheet,
		Input: key,
		Metadata: map[string]string{
			"project": q.Project, "snapshot": q.Version, "limit": strconv.Itoa(q.Limit),
			"observation": r.event.ID, "observation_revision": r.event.Revision, "view_revision": r.saved.Revision(),
			"sampling": string(sample), "selection": string(rules),
			"input_codec": q.Input.ID + "@" + q.Input.Version, "output_codec": q.Output.ID + "@" + q.Output.Version,
			"reference_codec": q.Reference.ID + "@" + q.Reference.Version,
		},
		Generation: &evaly.Generation{
			ParentCase:     v.Case.Revision,
			Generator:      "review-inbox-v1",
			Mode:           "replay",
			LabelValidated: false,
		},
	})
	return nil
}

// A trusted reviewer confirms a frozen copy of the draft against a separate
// accounting snapshot. The observed answer is never an argument to this step.
type decision struct {
	approved draft
	amount   int64
}

func (s source) confirm(ctx context.Context, parent corpus, c collection, d decision) (corpus, counts, error) {
	if err := ctx.Err(); err != nil {
		return corpus{}, counts{}, err
	}
	if c.filter != s.filter || len(c.pending.Cases) != 1 || s.parent != parent.Revision() || parent.Revision() == "" ||
		c.pending.ParentRevision != parent.Revision() ||
		!reflect.DeepEqual(d.approved, c.pending) {
		return corpus{}, counts{}, errDenied
	}
	if _, err := s.losses(); err != nil {
		return corpus{}, counts{}, err
	}
	raw, err := json.Marshal(c.pending)
	if err != nil || string(raw) != c.frozen {
		return corpus{}, counts{}, errDenied
	}
	row := c.pending.Cases[0]
	p, ok := s.permitted[row.Metadata["observation"]]
	if !ok || p.project != sourceQuery().Project || p.revision == "" ||
		p.revision != row.Metadata["observation_revision"] {
		return corpus{}, counts{}, errDenied
	}
	if row.Generation == nil || row.Generation.LabelValidated || row.Reference != nil ||
		row.Input != (period{"2026-10", "r3"}) ||
		d.amount != 20000-22000 {
		return corpus{}, counts{}, evaly.ErrInvalid
	}
	cases, err := parent.Cases()
	if err != nil {
		return corpus{}, counts{}, err
	}
	g := *row.Generation
	g.LabelValidated = true
	row.Generation = &g
	row.Reference = &d.amount
	next := draft{Selection: c.pending.Selection, ParentRevision: parent.Revision(), Cases: append(cases, row)}
	ds, err := next.Seal(periodCodec(), moneyCodec())
	if err = errors.Join(err, ctx.Err()); err != nil {
		return corpus{}, counts{}, err
	}
	c.stats.confirmed++
	return ds, c.stats, nil
}

func (s source) appendPage(
	ctx context.Context,
	out *collection,
	part page,
	q query,
	selected map[evaly.CaseIdentity]bool,
) error {
	for _, row := range part.rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.authorized(q, row); err != nil {
			return err
		}
		if err := out.add(row, q, selected, s.filter); err != nil {
			return err
		}
	}
	return nil
}
