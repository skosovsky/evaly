package quality_test

import (
	"context"
	"slices"
	"testing"

	"github.com/skosovsky/evaly"
)

type slot struct {
	id     evaly.CaseIdentity
	repeat int
}

type stability struct {
	population, covered, successes, anyPass, allPass, missingSlots, repeats int
}

func (s stability) rates() (string, string, string, string) {
	coverage := fraction(s.covered, s.population)
	mean := fraction(s.successes, s.covered*s.repeats)
	return coverage, mean, fraction(s.anyPass, s.covered), fraction(s.allPass, s.covered)
}

// Input comes from a sealed experiment. Count only complete cases.
func summarize(x evaly.Experiment) stability {
	r := x.Record()
	s := stability{population: len(r.Manifest.Cases), repeats: r.Manifest.Plan.Repeats}
	last := map[slot]evaly.TrialRecord{}
	for _, tr := range r.Trials {
		key := slot{evaly.CaseIdentity{ID: tr.CaseID, Revision: tr.CaseRevision}, tr.Repeat}
		if prev, ok := last[key]; !ok || prev.Attempt < tr.Attempt {
			last[key] = tr
		}
	}
	for _, id := range r.Manifest.Cases {
		hits, missing := 0, 0
		for i := range s.repeats {
			tr := last[slot{id, i}]
			pass, known := evaly.AssertionOutcome(tr.Grades, r.Manifest.Plan.AssertionPolicy)
			switch {
			case tr.Status != evaly.Completed || tr.GradingState != "complete" || len(tr.Grades) != len(r.Manifest.Graders) || tr.UsageError != "" || !known:
				missing++
			case pass:
				hits++
			}
		}
		if missing != 0 {
			s.missingSlots += missing
			continue
		}
		s.covered++
		s.successes += hits
		if hits > 0 {
			s.anyPass++
		}
		if hits == s.repeats {
			s.allPass++
		}
	}
	return s
}

func TestRepeatStability(t *testing.T) {
	// Arrange.
	left := fixture(t, "stable", "retry", [2][]string{{"1", "1"}, {"0", "0"}}, true)
	right := fixture(t, "variable", "retry", [2][]string{{"1", "0"}, {"0", "1"}}, false)
	x, err := evaly.Run(t.Context(), left)
	requireOK(t, err)
	y, err := evaly.Run(t.Context(), right)
	requireOK(t, err)
	objective := evaly.AssertionObjective{ID: "success", Revision: "1", Policy: "all"}
	// Act.
	a, b := summarize(x), summarize(y)
	c, err := evaly.Compare(x, y, objective, gate())
	// Assert.
	requireOK(t, err)
	if c.Verdict != evaly.GatePass || c.MatchedCases != 2 || c.MatchedBaselineMean != .5 ||
		c.MatchedCandidateMean != .5 ||
		c.Delta != 0 {
		t.Fatal(c)
	}
	if len(x.Record().Trials) != 5 || c.BaselineAggregate.SetupFailures != 1 || len(y.Record().Trials) != 4 {
		t.Fatal(c.BaselineAggregate)
	}
	t.Logf("planned slots=4 attempts=%d setup retries=%d", len(x.Record().Trials), c.BaselineAggregate.SetupFailures)
	for i, s := range []stability{a, b} {
		coverage, mean, anyPass, allPass := s.rates()
		t.Logf(
			"%s N=%d coverage=%s mean=%s any=%s all=%s",
			[]string{"11/00", "10/01"}[i],
			s.covered,
			coverage,
			mean,
			anyPass,
			allPass,
		)
		if s.covered != 2 || s.repeats != 2 || s.successes != 2 || s.missingSlots != 0 {
			t.Fatal(s)
		}
	}
	if a.anyPass != 1 || a.allPass != 1 || b.anyPass != 2 || b.allPass != 0 {
		t.Fatal(a, b)
	}
}

func TestIncompleteRepeats(t *testing.T) {
	// Arrange.
	partial := fixture(t, "partial", "missing", [2][]string{{"1", "?"}, {"0", "1"}}, false)
	empty := fixture(t, "unavailable", "missing", [2][]string{{"?", "?"}, {"?", "?"}}, false)
	x, err := evaly.Run(t.Context(), partial)
	requireOK(t, err)
	y, err := evaly.Run(t.Context(), empty)
	requireOK(t, err)
	// Act.
	a, b := summarize(x), summarize(y)
	unknown, _, _, _ := (stability{}).rates()
	coverage, mean, one, all := b.rates()
	partialCases, emptyCases := a.population-a.covered, b.population-b.covered
	// Assert.
	if partialCases != 1 || a.missingSlots != 1 || a.covered != 1 || a.successes != 1 || a.anyPass != 1 ||
		a.allPass != 0 {
		t.Fatal(a)
	}
	if emptyCases != 2 || b.missingSlots != 4 || coverage != "0/2 (0%)" ||
		!slices.Equal(
			[]string{unknown, mean, one, all},
			[]string{"unavailable", "unavailable", "unavailable", "unavailable"},
		) {
		t.Fatal(b, coverage, unknown, mean, one, all)
	}
	t.Logf(
		"partial incomplete cases=%d coverage=%s missing slots=%d empty incomplete cases=%d missing slots=%d coverage=%s mean=%s unknown population coverage=%s",
		partialCases,
		fraction(a.covered, a.population),
		a.missingSlots,
		emptyCases,
		b.missingSlots,
		coverage,
		mean,
		unknown,
	)
}

func TestCleanupAfterMeasuredRepeat(t *testing.T) {
	// Arrange.
	rows := [2][]string{{"1", "1"}, {"0", "0"}}
	left := fixture(t, "control", "cleanup", rows, false)
	right := fixture(t, "cleanup-failure", "cleanup", rows, false)
	lifecycle, ok := right.Lifecycle.(evaly.LifecycleFuncs[int])
	if !ok {
		t.Fatal("fixture lifecycle")
	}
	first := true
	lifecycle.CleanupFunc = func(context.Context, int) error {
		if first {
			first = false
			return evaly.ErrIncomplete
		}
		return nil
	}
	right.Lifecycle = lifecycle
	x, err := evaly.Run(t.Context(), left)
	requireOK(t, err)
	y, err := evaly.Run(t.Context(), right)
	requireOK(t, err)
	objective := evaly.AssertionObjective{ID: "success", Revision: "1", Policy: "all"}
	// Act.
	result := summarize(y)
	c, err := evaly.Compare(x, y, objective, gate())
	// Assert.
	requireOK(t, err)
	if c.Verdict != evaly.GatePass || c.CandidateAggregate.CleanupFailures != 1 || c.MatchedCases != 2 ||
		c.MatchedCandidateMean != .5 ||
		result.covered != c.MatchedCases ||
		result.successes != 2 {
		t.Fatal(c.Verdict, c.CandidateAggregate, result)
	}
	t.Log("Quality passed with two measured cases. Cleanup failed once. Host approval withheld.")
}
