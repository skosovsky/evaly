package replay_test

import (
	"context"
	"errors"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/internal/fixtures"
	"github.com/skosovsky/evaly/replay"
)

func assertionGate() evaly.ComparisonPolicy {
	o := evaly.AssertionObjective{ID: "assertions", Revision: "v1", Policy: "all"}
	return evaly.ComparisonPolicy{
		Version:       2,
		ObjectiveKind: evaly.AssertionObjectiveKind,
		Objective:     o.Identity(),
		Gate:          fixtures.Gate(),
	}
}

func publish(t *testing.T, h *host, x, y evaly.Experiment, left, right []replay.Binding) replay.Source {
	t.Helper()
	s, err := replay.Seal(h.tenant, x, y, left, right)
	must(t, err)
	must(t, evaly.SaveExperiment(t.Context(), h.store, x))
	must(t, evaly.SaveExperiment(t.Context(), h.store, y))
	return s
}

func rescore(t *testing.T, h *host, s replay.Source, g grader) replay.Catalog {
	t.Helper()
	batch, err := h.load.Prepare(t.Context(), s, s.Pin(), []grader{g})
	must(t, err)
	r, err := batch.Score(t.Context(), "new", h.store)
	must(t, err)
	return replay.Catalog{Source: s, SourcePin: s.Pin(), Result: r, ResultPin: r.Pin()}
}

func TestIndependentGraderChange(t *testing.T) {
	// Arrange.
	h := setup(t, "tenant", 1)
	var left, right []replay.Binding
	a, b := h.config(t, "left", 2, &left), h.config(t, "right", 2, &right)
	b.Graders = []grader{local("different")}
	_, _, pairedErr := evaly.RunPaired(t.Context(), a, b, "rejected")
	if pairedErr == nil || h.target.Load() != 0 {
		t.Fatal(pairedErr)
	}
	x, err := evaly.Run(t.Context(), a)
	must(t, err)
	y, err := evaly.Run(t.Context(), b)
	must(t, err)
	s := publish(t, h, x, y, left, right)
	c := rescore(t, h, s, local("common"))
	gate := assertionGate()
	o, err := gate.Resolve()
	must(t, err)
	// Act.
	original, err := evaly.Compare(x, y, o, gate.Gate)
	must(t, err)
	report, err := h.load.Compare(t.Context(), c, h.store, gate)
	// Assert.
	must(t, err)
	if original.Verdict != evaly.GateInvalid || report.Metrics.Verdict != evaly.GateFail ||
		report.Metrics.MatchedCases != 1 ||
		report.PairID != "" ||
		x.Record().Manifest.PairSchedule != nil ||
		y.Record().Manifest.PairSchedule != nil ||
		h.target.Load() != 4 {
		t.Fatal(original.Verdict, report)
	}
}

func TestIncompatibleSources(t *testing.T) {
	h := setup(t, "tenant", 1)
	for _, name := range []string{"dataset", "pair", "mixed", "projection", "capture", "plan", "same", "incomplete"} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			var left, right []replay.Binding
			a, b := h.config(t, "x"+name, 1, &left), h.config(t, "y"+name, 1, &right)
			switch name {
			case "dataset":
				cases, err := b.Dataset.Cases()
				must(t, err)
				cases[0].Input.Amount++
				b.Dataset, err = (evaly.DatasetDraft[input, int]{Cases: cases, Selection: "all"}).Seal(
					h.load.Input,
					h.load.Reference,
				)
				must(t, err)
			case "projection":
				b.ProjectionRevision = "other"
			case "capture":
				b.Capture.MaxBytes++
			case "plan":
				b.Plan.Seed++
			}
			x, err := evaly.Run(t.Context(), a)
			must(t, err)
			y, err := evaly.Run(t.Context(), b)
			must(t, err)
			switch name {
			case "same":
				y = x
			case "pair", "mixed":
				x, err = evaly.LoadExperiment(t.Context(), h.store, "base")
				must(t, err)
				left = h.source.Baseline.Rows
				if name == "pair" {
					_, y, err = evaly.RunPaired(t.Context(), a, b, "other")
					must(t, err)
				}
			case "incomplete":
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				y, err = evaly.Run(ctx, b)
				must(t, err)
			}
			// Act.
			_, err = replay.Seal(h.tenant, x, y, left, right)
			// Assert.
			if !errors.Is(err, evaly.ErrConflict) {
				t.Fatal(name, err)
			}
		})
	}
}

func TestTargetFailureCannotScore(t *testing.T) {
	// Arrange.
	h := setup(t, "tenant", 1)
	var left, right []replay.Binding
	a, b := h.config(t, "x", 1, &left), h.config(t, "y", 1, &right)
	b.Target = evaly.TargetFunc[input, output, env](
		func(context.Context, input, evaly.TrialContext[env]) (evaly.TargetResult[output], error) {
			return evaly.TargetResult[output]{Usage: evaly.Usage{Known: true}}, evaly.ErrTarget
		},
	)
	x, y, err := evaly.RunPaired(t.Context(), a, b, "failed")
	must(t, err)
	catalog := rescore(t, h, publish(t, h, x, y, left, right), local("common"))
	// Act.
	r, err := h.load.Compare(t.Context(), catalog, h.store, assertionGate())
	// Assert.
	must(t, err)
	m := r.Metrics
	if m.Verdict != evaly.GateInconclusive || m.CandidateExecution.TargetErrors != 1 || m.MatchedCases != 0 ||
		m.CandidateAggregate.Excluded[0].Reason != "target_error" {
		t.Fatal(m)
	}
}

func TestScaleAfterGap(t *testing.T) {
	// Arrange.
	h := setup(t, "tenant", 2)
	h.load.Permit = func(_ context.Context, b replay.Binding) (bool, error) {
		return b.Run != "candidate" || b.Repeat != 0, nil
	}
	g := local("metric")
	g.Evaluate = func(_ context.Context, v view) (evaly.Grade, error) {
		unit := "score"
		if v.Evidence.Events[0].CorrelationID == replay.Correlation(
			h.tenant,
			"candidate",
			h.source.Candidate.Rows[1].Trial,
		) {
			unit = "other"
		}
		return evaly.Grade{
			Status: evaly.Scored,
			Metrics: []evaly.Metric{
				{Name: "tone", Unit: unit, ScaleRevision: "one", Maximum: 1, Direction: "higher", Value: 1},
			},
		}, nil
	}
	catalog := rescore(t, h, h.source, g)
	p := assertionGate()
	p.ObjectiveKind = evaly.NumericObjectiveKind
	p.Objective = evaly.ObjectiveIdentity{
		ID:                  "tone",
		Revision:            "1",
		SourceGrader:        "tone",
		SourceMetric:        "tone",
		Unit:                "score",
		ScaleRevision:       "one",
		Maximum:             1,
		Direction:           "higher",
		EligibilityRevision: evaly.AllDeclaredEligibility,
		MissingnessRevision: evaly.AllRepeatsRequiredMissingness,
		AggregationRevision: "repeat-mean-case-mean-v1",
	}
	// Act.
	r, err := h.load.Compare(t.Context(), catalog, h.store, p)
	// Assert.
	must(t, err)
	m := r.Metrics
	if m.Verdict != evaly.GateInvalid || m.MeasurementDiagnostic == nil ||
		m.MeasurementDiagnostic.Side != "candidate" ||
		m.MeasurementDiagnostic.Repeat != 1 ||
		m.MatchedMeansAvailable {
		t.Fatal(m)
	}
}
