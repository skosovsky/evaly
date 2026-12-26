package evaly_test

import (
	"context"
	"errors"
	"testing"

	"github.com/skosovsky/evaly"
)

func fillObjective() evaly.NumericObjective {
	return evaly.NumericObjective{Descriptor: evaly.ObjectiveIdentity{
		SourceGrader: "exact", SourceMetric: "fill", ID: "fill", Revision: "1", Unit: "fraction",
		ScaleRevision: "1", Maximum: 1, Direction: "higher", EligibilityRevision: evaly.AllDeclaredEligibility,
		MissingnessRevision: evaly.AllRepeatsRequiredMissingness, AggregationRevision: "repeat-mean-case-mean-v1",
	}}
}

func fillPair(t *testing.T, gap int, change func(*evaly.Metric), retry bool) (evaly.Experiment, evaly.Experiment, int) {
	t.Helper()
	calls := 0
	b, c := config(t, 3), config(t, 3)
	b.ID, c.ID = "base", "candidate"
	for _, cfg := range []*evaly.RunConfig[input, int, int, *int]{&b, &c} {
		cfg.Plan.Repeats, cfg.Plan.Concurrency, cfg.Plan.MaxAttempts = 2, 1, 2
		candidate := cfg == &c
		cfg.Target = evaly.TargetFunc[input, int, *int](
			func(_ context.Context, _ input, tr evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
				if candidate {
					calls++
				}
				return evaly.TargetResult[int]{Output: tr.Repeat, Usage: evaly.Usage{Known: true, Units: 1}}, nil
			},
		)
		cfg.Graders[0] = fillGrader(candidate, gap, change)
	}
	if retry {
		lifecycle := c.Lifecycle.(evaly.LifecycleFuncs[*int])
		lifecycle.ResetFunc = func(context.Context, *int) error {
			if retry {
				retry = false
				return errors.New("reset")
			}
			return nil
		}
		c.Lifecycle = lifecycle
	}
	base, candidate, err := evaly.RunPaired(t.Context(), b, c, "paired")
	if err != nil {
		t.Fatal(err)
	}
	return base, candidate, calls
}

func compareFill(t *testing.T, b, c evaly.Experiment, o evaly.Objective, coverage float64) evaly.Comparison {
	t.Helper()
	p := evaly.GatePolicy{Revision: "gate-v1", MinimumMatchedCases: 2, MinimumCoverage: 0.6,
		MinimumMatchedCoverage: coverage, QualityThreshold: 0.7, MaximumRegression: 0.4, BootstrapSamples: 100}
	result, err := evaly.Compare(b, c, o, p)
	if err != nil {
		t.Fatal(err)
	}
	again, err := evaly.Compare(b, c, o, p)
	if err != nil || result.Revision == "" || result.Revision != again.Revision {
		t.Fatal(err, result.Revision, again.Revision)
	}
	return result
}

func TestDenominator(t *testing.T) {
	for field, change := range map[string]func(*evaly.Metric){
		"unit":      func(m *evaly.Metric) { m.Unit = "seconds" },
		"minimum":   func(m *evaly.Metric) { m.Minimum = -1 },
		"maximum":   func(m *evaly.Metric) { m.Maximum = 2 },
		"direction": func(m *evaly.Metric) { m.Direction = "lower" },
		"scale":     func(m *evaly.Metric) { m.ScaleRevision = "2" },
	} {
		for repeat, order := range []string{"badfirst", "badlast"} {
			t.Run(field+"/"+order, func(t *testing.T) {
				// Arrange.
				base, candidate, calls := fillPair(t, 1-repeat, change, false)
				checkFillConflict(t, base, candidate, calls, repeat)
			})
		}
	}
}

func TestDenominatorMissingAndRetry(t *testing.T) {
	// Arrange.
	b, c, calls := fillPair(t, 0, nil, false)
	rb, rc, retries := fillPair(t, -1, nil, true)
	o := fillObjective()
	// Act.
	r := compareFill(t, b, c, o, 0.6)
	strict := compareFill(t, b, c, o, 1)
	recovered := compareFill(t, rb, rc, o, 1)
	// Assert.
	if calls != 6 || r.MatchedEligible != 3 || r.MatchedCases != 2 || r.MatchedCandidateMean != 0.75 ||
		r.Delta != -0.25 || r.Verdict != evaly.GatePass || strict.Verdict != evaly.GateInconclusive ||
		len(r.CandidateAggregate.Excluded) != 1 || r.CandidateAggregate.Excluded[0].Reason != "metric_missing" {
		t.Fatal(r, strict, calls)
	}
	if retries != 6 || recovered.MatchedCases != 3 || recovered.CandidateAggregate.SetupFailures != 1 ||
		len(rc.Record().Trials) != 7 || recovered.Verdict != evaly.GatePass {
		t.Fatal(recovered, retries)
	}
}

func fillGrader(candidate bool, gap int, change func(*evaly.Metric)) evaly.GraderFunc[input, int, int] {
	return evaly.GraderFunc[input, int, int]{
		Identity: evaly.GraderRevision{ID: "exact", Implementation: "go-v1", Rubric: "equal-v1"},
		Evaluate: func(_ context.Context, v evaly.View[input, int, int]) (evaly.Grade, error) {
			g := evaly.Grade{Status: evaly.Scored, Assertions: []evaly.Assertion{{Name: "currency", Pass: true}}}
			m := evaly.Metric{
				Name:          "fill",
				Value:         1,
				Unit:          "fraction",
				Maximum:       1,
				Direction:     "higher",
				ScaleRevision: "1",
			}
			if candidate && v.Case.ID == "b" {
				if v.Output == gap {
					return g, nil
				}
				if change != nil {
					change(&m)
				}
			}
			if candidate && v.Case.ID == "c" && v.Output == 1 {
				m.Value = 0
			}
			g.Metrics = []evaly.Metric{m}
			return g, nil
		},
	}
}

func checkFillConflict(t *testing.T, base, candidate evaly.Experiment, calls, repeat int) {
	t.Helper()
	o := fillObjective()
	for _, objective := range []evaly.Objective{o, &o} {
		for _, coverage := range []float64{0.6, 1} {
			// Act.
			left := compareFill(t, candidate, base, objective, coverage)
			right := compareFill(t, base, candidate, objective, coverage)
			// Assert.
			for side, r := range map[string]evaly.Comparison{"baseline": left, "candidate": right} {
				d := r.MeasurementDiagnostic
				if calls != 6 || r.Verdict != evaly.GateInvalid || r.MatchedMeansAvailable || d == nil ||
					d.Side != side || d.CaseID != "b" || d.Repeat != repeat || d.Category != "measurement_callback" {
					t.Fatalf(
						"%T coverage=%g side=%s calls=%d verdict=%s diagnostic=%+v",
						objective,
						coverage,
						side,
						calls,
						r.Verdict,
						d,
					)
				}
			}
		}
	}
}

func TestFailedRepeatKeepsFirstReasonAndStopsCallbacks(t *testing.T) {
	// Arrange.
	cfg := config(t, 3)
	cfg.Plan.Repeats = 2
	cfg.Graders[0] = fillGrader(true, 1, nil)
	cfg.Target = evaly.TargetFunc[input, int, *int](
		func(_ context.Context, i input, tr evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
			output := evaly.TargetResult[int]{Output: tr.Repeat, Usage: evaly.Usage{Known: true, Units: 1}}
			if i.Numbers[0] == 1 && tr.Repeat == 0 {
				return output, errors.New("failed")
			}
			return output, nil
		},
	)
	exp, err := evaly.Run(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	numeric := fillObjective()
	calls := 0
	custom := evaly.ObjectiveFuncs{
		Descriptor: numeric.Identity(), Select: numeric.Eligible,
		Evaluate: func(r evaly.TrialRecord) (evaly.Measurement, error) {
			calls++
			if r.CaseID == "b" {
				t.Fatal("callback after failure", r.Repeat)
			}
			return numeric.Measure(r)
		},
	}
	for _, obj := range []evaly.Objective{numeric, custom} {
		// Act.
		r := compareFill(t, exp, exp, obj, 0.6)
		// Assert.
		for _, a := range []evaly.Aggregate{r.BaselineAggregate, r.CandidateAggregate} {
			if len(a.Excluded) != 1 || a.Excluded[0].CaseID != "b" ||
				a.Excluded[0].Reason != string(evaly.TargetError) {
				t.Fatal(a.Excluded)
			}
		}
	}
	if calls != 16 {
		t.Fatal(calls)
	}
}
