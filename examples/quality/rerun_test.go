package quality_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/skosovsky/evaly"
)

type payrollView = evaly.View[period, int64, int64]

func payrollRun(id string, ds corpus, fixed bool, calls *int) evaly.RunConfig[period, int64, int64, *int] {
	return evaly.RunConfig[period, int64, int64, *int]{
		ID:          id,
		Dataset:     ds,
		OutputCodec: moneyCodec(),
		Plan: evaly.RunPlan{
			Repeats:         1,
			Concurrency:     1,
			MaxAttempts:     1,
			Timeout:         5 * time.Second,
			CleanupTimeout:  time.Second,
			AssertionPolicy: "all",
		},
		Lifecycle: evaly.LifecycleFuncs[*int]{
			IdentityValue: evaly.LifecycleIdentity{Fixture: "payroll", Reset: "fresh", Isolation: evaly.Isolated},
			PrepareFunc:   func(context.Context, string) (*int, error) { return new(int), nil },
			ResetFunc:     func(_ context.Context, v *int) error { *v = 0; return nil },
			CleanupFunc:   func(context.Context, *int) error { return nil },
		},
		Target: evaly.TargetFunc[period, int64, *int](
			func(ctx context.Context, p period, tr evaly.TrialContext[*int]) (evaly.TargetResult[int64], error) {
				*calls++
				if *tr.Environment != 0 || p.Month != "2026-10" || (p.Sheet != "r2" && p.Sheet != "r3") {
					return evaly.TargetResult[int64]{}, evaly.ErrInvalid
				}
				*tr.Environment = 1
				result := int64(-1000)
				if p.Sheet == "r3" {
					result = 2000
					if fixed {
						result = -2000
					}
				}
				return evaly.TargetResult[int64]{Output: result, Usage: evaly.Usage{Known: true}}, ctx.Err()
			},
		),
		Provenance: evaly.Provenance{Target: id, Unknown: []string{"model", "prompt", "tools", "policy"}},
		Capture: evaly.CaptureConfig{
			Policy:     evaly.FieldPolicy{ID: "none"},
			KnownKinds: []string{"action"},
			MaxEvents:  1,
			MaxBytes:   1024,
		},
		ProjectionRevision: "amount-v1",
		Project: func(_ context.Context, c item, out int64, ev evaly.EvidenceRecord) (payrollView, error) {
			return payrollView{Case: c, Output: out, Evidence: ev}, nil
		},
		Graders: []evaly.Grader[period, int64, int64]{evaly.GraderFunc[period, int64, int64]{
			Identity: evaly.GraderRevision{ID: "sign", Implementation: "host", Rubric: "exact-kopecks"},
			Evaluate: func(_ context.Context, v payrollView) (evaly.Grade, error) {
				if v.Case.Reference == nil {
					return evaly.Grade{}, evaly.ErrIncomplete
				}
				return evaly.Grade{
					Status:     evaly.Scored,
					Usage:      evaly.Usage{Known: true},
					Assertions: []evaly.Assertion{{Name: "correct", Pass: v.Output == *v.Case.Reference}},
				}, nil
			},
		}},
	}
}

func TestRerunExpandedCorpus(t *testing.T) {
	// Arrange.
	s, i, parent := importFixture(t, "higher")
	var leftCalls, rightCalls int
	c, err := s.collect(t.Context(), parent, i.read)
	requireOK(t, err)
	ds, _, err := s.confirm(t.Context(), parent, c, review(t, c.pending))
	requireOK(t, err)
	objective := evaly.AssertionObjective{ID: "accuracy", Revision: "1", Policy: "all"}
	// Act.
	x, y, err := evaly.RunPaired(
		t.Context(),
		payrollRun("legacy-sign", ds, false, &leftCalls),
		payrollRun("correct-sign", ds, true, &rightCalls),
		"expanded",
	)
	requireOK(t, err)
	comparison, err := evaly.Compare(x, y, objective, gate())
	// Assert.
	requireOK(t, err)
	if leftCalls != 2 || rightCalls != 2 || x.Record().Manifest.Dataset != ds.Revision() ||
		y.Record().Manifest.Dataset != ds.Revision() {
		t.Fatal(leftCalls, rightCalls)
	}
	if comparison.Verdict != evaly.GatePass || comparison.MatchedCases != 2 || comparison.Delta != .5 ||
		comparison.MatchedCandidateMean != 1 {
		t.Fatal(comparison.Verdict, comparison.Pairs)
	}
	t.Logf(
		"new targets=%d+%d matched=%d delta=%.1f",
		leftCalls,
		rightCalls,
		comparison.MatchedCases,
		comparison.Delta,
	)
}

func TestCompareDatasetBoundary(t *testing.T) {
	// Arrange. Keep every run unpaired so only the corpus changes.
	s, i, parent := importFixture(t, "higher")
	c, err := s.collect(t.Context(), parent, i.read)
	requireOK(t, err)
	ds, _, err := s.confirm(t.Context(), parent, c, review(t, c.pending))
	requireOK(t, err)
	var a, b, d int
	old, err := evaly.Run(t.Context(), payrollRun("original", parent, false, &a))
	requireOK(t, err)
	control, err := evaly.Run(t.Context(), payrollRun("fixed", parent, true, &b))
	requireOK(t, err)
	expanded, err := evaly.Run(t.Context(), payrollRun("fixed", ds, true, &d))
	requireOK(t, err)
	objective := evaly.AssertionObjective{ID: "accuracy", Revision: "1", Policy: "all"}
	// Act.
	same, err := evaly.Compare(old, control, objective, gate())
	rejected, badErr := evaly.Compare(old, expanded, objective, gate())
	// Assert.
	requireOK(t, err)
	requireOK(t, badErr)
	if a != 1 || b != 1 || d != 2 || same.Verdict != evaly.GatePass || same.MatchedCases != 1 {
		t.Fatal(a, b, d, same.Verdict, same.Reasons)
	}
	if rejected.Verdict != evaly.GateInvalid || !slices.Contains(rejected.Reasons, "incompatible_manifests") ||
		rejected.MatchedMeansAvailable {
		t.Fatal(rejected.Verdict, rejected.Reasons)
	}

	t.Logf("same=%s expanded=%s calls=%d+%d+%d", same.Verdict, rejected.Verdict, a, b, d)
}
