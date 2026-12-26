package evaly_test

import (
	"context"
	"errors"
	"testing"
	"time"

	e "github.com/skosovsky/evaly"
)

type ticketID int64
type request struct{ Ticket ticketID }
type answer struct {
	Repeat   int
	Currency string
}
type truth struct{ Currency string }
type fixture struct{ local bool }
type config = e.RunConfig[request, answer, truth, fixture]
type view = e.View[request, answer, truth]

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func runConfig(t *testing.T, mode string, calls *int) config {
	t.Helper()
	var cases []e.Case[request, truth]
	for i, id := range []string{"a", "b", "c"} {
		cases = append(
			cases,
			e.Case[request, truth]{ID: id, Input: request{ticketID(101 + i)}, Reference: &truth{"EUR"}},
		)
	}
	ds, err := (e.DatasetDraft[request, truth]{Cases: cases, Selection: "all"}).Seal(
		e.JSONCodec[request]{ID: "input", Version: "1"},
		e.JSONCodec[truth]{ID: "truth", Version: "1"},
	)
	check(t, err)
	resets := 0
	return config{
		ID:          mode,
		Dataset:     ds,
		OutputCodec: e.JSONCodec[answer]{ID: "answer", Version: "1"},
		Lifecycle: e.LifecycleFuncs[fixture]{
			IdentityValue: e.LifecycleIdentity{Fixture: "sandbox-v1", Reset: "empty-v1", Isolation: e.Isolated},
			PrepareFunc:   func(context.Context, string) (fixture, error) { return fixture{true}, nil },
			ResetFunc: func(context.Context, fixture) error {
				resets++
				if mode == "retry" && resets == 1 {
					return errors.New("reset")
				}
				return nil
			},
			CleanupFunc: func(context.Context, fixture) error { return nil }},
		Target: e.TargetFunc[request, answer, fixture](
			func(ctx context.Context, in request, tr e.TrialContext[fixture]) (e.TargetResult[answer], error) {
				*calls++
				err := tr.Evidence.Record(ctx, e.Event{Version: 1, Sequence: 1, Kind: "quote"})
				return e.TargetResult[answer]{Output: answer{tr.Repeat, "EUR"}, Usage: e.Usage{Known: true}}, err
			},
		),
		Capture: e.CaptureConfig{
			Policy:     e.FieldPolicy{ID: "no-payload-v1"},
			KnownKinds: []string{"quote"},
			MaxEvents:  1,
			MaxBytes:   1024,
		},
		ProjectionRevision: "safe-v1",
		Project: func(_ context.Context, cs e.Case[request, truth], out answer, ev e.EvidenceRecord) (view, error) {
			return view{Case: cs, Output: out, Evidence: ev}, nil
		},
		Graders: []e.Grader[request, answer, truth]{e.GraderFunc[request, answer, truth]{
			Identity: e.GraderRevision{ID: "exact", Implementation: "1", Rubric: "v1"},
			Evaluate: func(_ context.Context, v view) (e.Grade, error) {
				out := e.Grade{
					Status: e.Scored,
					Usage:  e.Usage{Known: true},
					Assertions: []e.Assertion{
						{Name: "currency", Pass: v.Output.Currency == v.Case.Reference.Currency},
						{Name: "approved", Pass: v.Case.Input.Ticket != 103},
					},
				}
				metric := e.Metric{
					Name:          "fill",
					Value:         1,
					Unit:          "fraction",
					Minimum:       0,
					Maximum:       1,
					Direction:     "higher",
					ScaleRevision: "1",
				}
				if v.Case.ID == "b" && mode == "missing" {
					if v.Output.Repeat == 0 {
						return out, nil
					}
				}
				if v.Case.ID == "c" && mode != "base" && v.Output.Repeat == 1 {
					metric.Value = 0
				}
				out.Metrics = []e.Metric{metric}
				return out, nil
			}}},
		Plan: e.RunPlan{
			Repeats:         2,
			MaxAttempts:     2,
			Concurrency:     1,
			Timeout:         time.Second,
			CleanupTimeout:  time.Second,
			AssertionPolicy: "all",
		},
		Provenance: e.Provenance{Target: mode, Unknown: []string{"model", "prompt", "tools", "policy"}},
	}
}
func numeric() e.NumericObjective {
	return e.NumericObjective{
		Descriptor: e.ObjectiveIdentity{
			SourceGrader:        "exact",
			SourceMetric:        "fill",
			ID:                  "fill",
			Revision:            "1",
			Unit:                "fraction",
			ScaleRevision:       "1",
			Minimum:             0,
			Maximum:             1,
			Direction:           "higher",
			EligibilityRevision: e.AllDeclaredEligibility,
			MissingnessRevision: e.AllRepeatsRequiredMissingness,
			AggregationRevision: "repeat-mean-case-mean-v1",
		},
	}
}
func policy() e.GatePolicy {
	return e.GatePolicy{
		Revision:               "gate-v1",
		MinimumMatchedCases:    2,
		MinimumCoverage:        0.6,
		MinimumMatchedCoverage: 0.6,
		QualityThreshold:       0.7,
		MaximumRegression:      0.4,
		BootstrapSamples:       100,
	}
}
func TestDenominator(t *testing.T) {
	for _, mode := range []string{"missing", "retry"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange
			calls := 0
			b, c := runConfig(t, "base", new(int)), runConfig(t, mode, &calls)
			gate := policy()
			// Act
			base, candidate, err := e.RunPaired(t.Context(), b, c, "paired")
			check(t, err)
			report, err := e.Compare(base, candidate, numeric(), gate)
			check(t, err)
			gate.MinimumMatchedCoverage = 1
			strict, err := e.Compare(base, candidate, numeric(), gate)
			check(t, err)
			// Assert
			t.Logf(
				"calls=%d setup_failures=%d matched=%d/%d candidate=%.3f delta=%.3f exclusions=%v verdict=%s strict=%s diagnostic=%+v",
				calls,
				report.CandidateAggregate.SetupFailures,
				report.MatchedCases,
				report.MatchedEligible,
				report.MatchedCandidateMean,
				report.Delta,
				report.CandidateAggregate.Excluded,
				report.Verdict,
				strict.Verdict,
				report.MeasurementDiagnostic,
			)
			if calls != 6 {
				t.Fatal(calls)
			}
			switch mode {
			case "missing":
				if report.MatchedEligible != 3 || report.MatchedCases != 2 || report.MatchedCandidateMean != 0.75 ||
					report.Delta != -0.25 ||
					report.Verdict != e.GatePass ||
					strict.Verdict != e.GateInconclusive {
					t.Error("wrong denominator or gate")
				}
			case "retry":
				if report.MatchedCases != 3 || report.CandidateAggregate.SetupFailures != 1 ||
					len(candidate.Record().Trials) != 7 {
					t.Error("setup retry mismatch")
				}
			}
		})
	}
}
