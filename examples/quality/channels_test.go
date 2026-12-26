package quality_test

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/skosovsky/evaly"
)

type transcript = evaly.View[int, string, int]

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Each character represents a turn. Send one judgment per dialogue to Compare.
func dialogue(_ context.Context, v transcript) (evaly.Grade, error) {
	g := evaly.Grade{Usage: evaly.Usage{Known: true}, Status: evaly.InsufficientEvidence}
	if v.Output == "" {
		return g, nil
	}
	pass := true
	for _, turn := range v.Output {
		if turn != '0' && turn != '1' {
			return g, nil
		}
		pass = pass && turn == '1'
	}
	g.Status = evaly.Scored
	g.Assertions = []evaly.Assertion{{Name: "all_turns", Pass: pass}}
	return g, nil
}

func fixture(t *testing.T, id, selection string, rows [2][]string, retry bool) evaly.RunConfig[int, string, int, int] {
	t.Helper()
	codec := evaly.JSONCodec[int]{ID: "index", Version: "1"}
	ds, err := (evaly.DatasetDraft[int, int]{Selection: selection, Cases: []evaly.Case[int, int]{{ID: selection + "-A", Input: 0}, {ID: selection + "-B", Input: 1}}}).Seal(
		codec,
		codec,
	)
	requireOK(t, err)
	return evaly.RunConfig[int, string, int, int]{
		ID:          id,
		Dataset:     ds,
		OutputCodec: evaly.JSONCodec[string]{ID: "turns", Version: "1"},
		Plan: evaly.RunPlan{
			Repeats:         len(rows[0]),
			Concurrency:     1,
			MaxAttempts:     2,
			Timeout:         5 * time.Second,
			CleanupTimeout:  time.Second,
			AssertionPolicy: "all",
		},
		Lifecycle: evaly.LifecycleFuncs[int]{
			IdentityValue: evaly.LifecycleIdentity{Fixture: "dialogue", Reset: "clean", Isolation: evaly.Isolated},
			PrepareFunc: func(context.Context, string) (int, error) {
				if retry {
					retry = false
					return 0, evaly.ErrIncomplete
				}
				return 0, nil
			},
			ResetFunc:   func(context.Context, int) error { return nil },
			CleanupFunc: func(context.Context, int) error { return nil },
		},
		Target: evaly.TargetFunc[int, string, int](
			func(_ context.Context, i int, tr evaly.TrialContext[int]) (evaly.TargetResult[string], error) {
				return evaly.TargetResult[string]{Output: rows[i][tr.Repeat], Usage: evaly.Usage{Known: true}}, nil
			},
		),
		Provenance: evaly.Provenance{Target: id, Unknown: []string{"model", "prompt", "tools", "policy"}},
		Capture: evaly.CaptureConfig{
			Policy:     evaly.FieldPolicy{ID: "none"},
			KnownKinds: []string{"action"},
			MaxEvents:  1,
			MaxBytes:   1024,
		},
		ProjectionRevision: "turns-v1",
		Project: func(_ context.Context, c evaly.Case[int, int], out string, ev evaly.EvidenceRecord) (transcript, error) {
			return transcript{Case: c, Output: out, Evidence: ev}, nil
		},
		Graders: []evaly.Grader[int, string, int]{
			evaly.GraderFunc[int, string, int]{
				Identity: evaly.GraderRevision{ID: "dialogue", Implementation: "host", Rubric: "all-turns"},
				Evaluate: dialogue,
			},
		},
	}
}

func gate() evaly.GatePolicy {
	return evaly.GatePolicy{
		Revision:               "sample",
		MinimumMatchedCases:    1,
		MinimumMatchedCoverage: 1,
		MinimumCoverage:        1,
		QualityThreshold:       .5,
		BootstrapSamples:       200,
		Seed:                   19,
	}
}

type channels map[evaly.CaseIdentity]string

func (index channels) objective(group, direction string) evaly.ObjectiveFuncs {
	success := evaly.AssertionObjective{ID: "success", Revision: "1", Policy: "all"}
	identity := success.Identity()
	identity.EligibilityRevision = "channels-v1-" + group
	if direction == "lower" {
		identity.ID = "failure"
		identity.Unit = "failure_fraction"
		identity.Direction = direction
	}
	return evaly.ObjectiveFuncs{Descriptor: identity,
		Select: func(id evaly.CaseIdentity) (evaly.Eligibility, error) {
			channel, found := index[id]
			if !found {
				return evaly.Eligibility{}, evaly.ErrConflict
			}
			if group != "all" && channel != group {
				return evaly.Eligibility{Reason: "other_channel"}, nil
			}
			return evaly.Eligibility{Eligible: true}, nil
		},
		Evaluate: func(tr evaly.TrialRecord) (evaly.Measurement, error) {
			m, err := success.Measure(tr)
			if direction == "lower" && m.Present {
				m.Value = 1 - m.Value
			}
			return m, err
		}}
}

func worst(c evaly.Comparison) *evaly.CaseDifference {
	if len(c.Pairs) == 0 {
		return nil
	}
	pair := slices.MinFunc(c.Pairs, func(a, b evaly.CaseDifference) int {
		if c.Objective.Direction == "lower" {
			return cmp.Compare(b.Difference, a.Difference)
		}
		return cmp.Compare(a.Difference, b.Difference)
	})
	return &pair
}

func fraction(n, d int) string {
	if d == 0 {
		return "unavailable"
	}
	return fmt.Sprintf("%d/%d (%.0f%%)", n, d, 100*float64(n)/float64(d))
}

func TestChannelSlices(t *testing.T) {
	// Arrange.
	left := fixture(t, "before", "dialogue", [2][]string{{"11"}, {"10"}}, false)
	right := fixture(t, "after", "dialogue", [2][]string{{"01"}, {"11"}}, false)
	x, y, err := evaly.RunPaired(t.Context(), left, right, "channels")
	requireOK(t, err)
	ids := x.Record().Manifest.Cases
	index := channels{ids[0]: "phone", ids[1]: "chat"}
	for _, direction := range []string{"higher", "lower"} {
		for _, group := range []string{"all", "chat", "phone", "empty"} {
			objective := index.objective(group, direction)
			// Act.
			c, compareErr := evaly.Compare(x, y, objective, gate())
			pair := worst(c)
			// Assert.
			requireOK(t, compareErr)
			delta := "unavailable"
			if c.MatchedMeansAvailable {
				delta = fmt.Sprintf("%.1f", c.Delta)
			}
			t.Logf(
				"%s %s delta=%s N=%d coverage=%s exclusions=%v/%v worst=%+v interval=%s verdict=%s",
				group,
				direction, delta,
				c.MatchedCases,
				fraction(c.MatchedCases, c.MatchedEligible),
				c.BaselineAggregate.Excluded,
				c.CandidateAggregate.Excluded,
				pair,
				c.UncertaintyReason,
				c.Verdict,
			)
			assertSlice(t, c, pair, group, direction)
		}
	}
	// Arrange. A stale channel index cannot silently exclude the new revision.
	delete(index, ids[0])
	index[evaly.CaseIdentity{ID: ids[0].ID, Revision: "old"}] = "phone"
	// Act.
	invalid, err := evaly.Compare(x, y, index.objective("phone", "higher"), gate())
	// Assert.
	if err != nil || invalid.Verdict != evaly.GateInvalid {
		t.Fatal(invalid.Verdict, err)
	}
}

func assertSlice(t *testing.T, c evaly.Comparison, pair *evaly.CaseDifference, group, direction string) {
	t.Helper()
	n := map[string]int{"all": 2, "chat": 1, "phone": 1, "empty": 0}[group]
	if c.MatchedCases != n || c.MatchedEligible != n || len(c.BaselineAggregate.Excluded) != 2-n ||
		!slices.Equal(c.CandidateAggregate.Excluded, c.BaselineAggregate.Excluded) ||
		c.Objective.EligibilityRevision != "channels-v1-"+group {
		t.Fatal(c)
	}
	if n == 0 {
		if c.MatchedMeansAvailable || c.CandidateAggregate.MeanAvailable || c.BaselineAggregate.MeanAvailable ||
			pair != nil ||
			c.Uncertainty != nil ||
			c.Verdict != evaly.GateInconclusive {
			t.Fatal(c)
		}
		return
	}
	if !c.MatchedMeansAvailable || c.MatchedCoverage != 1 || pair == nil || c.Uncertainty == nil ||
		c.Uncertainty.Cases != n {
		t.Fatal(c)
	}
	want := evaly.CaseDifference{CaseID: "dialogue-A", Baseline: 1, Candidate: 0, Difference: -1}
	if group == "chat" {
		want.CaseID = "dialogue-B"
	}
	if (group == "chat") != (direction == "lower") {
		want.Baseline, want.Candidate = 0, 1
		want.Difference = 1
	}
	if *pair != want {
		t.Fatal(pair, want)
	}
	if n == 2 {
		if c.Delta != 0 || c.MatchedBaselineMean != .5 || c.MatchedCandidateMean != .5 || c.Verdict != evaly.GatePass {
			t.Fatal(c)
		}
		return
	}
	if c.UncertaintyReason != "one_independent_case_degenerate" || c.Uncertainty.Lower != c.Uncertainty.Upper ||
		c.Delta != want.Difference ||
		(c.Verdict == evaly.GateFail) != (group == "phone") {
		t.Fatal(c)
	}
}
