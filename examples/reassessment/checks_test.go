package reassessment_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/replay"
)

func TestMissingRevision(t *testing.T) {
	// Arrange.
	e := runPair(t, true)
	var calls int
	catalog := e.rescore(t, "unknown", tone("replacement", .1, &calls))
	// Act.
	report, err := e.load.Compare(t.Context(), catalog, e.store, policy())
	// Assert.
	must(t, err)
	m := report.Metrics
	if m.MatchedCases != 5 || m.Verdict != evaly.GateInconclusive ||
		m.CandidateAggregate.Excluded[0].Reason != "metric_grader_unavailable" ||
		e.requests != 0 ||
		calls != 12 {
		t.Fatal(m)
	}
}

func TestRequiredAssessments(t *testing.T) {
	for _, name := range []string{"missing", "rubric", "wrong-index", "wrong-pin", "source", "wrong-trial"} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			e := runPair(t, false)
			var calls int
			catalog := e.rescore(t, "sealed", tone("replacement", .1, &calls))
			last := &catalog.Result.Rows[len(catalog.Result.Rows)-1]
			switch name {
			case "missing":
				must(t, os.Remove(filepath.Join(e.dir, last.ID+".json")))
			case "rubric":
				catalog.Result.Planned[0].Rubric = "different"
				catalog.ResultPin = catalog.Result.Pin()
			case "wrong-index":
				catalog.Result.Rows[0] = *last
			case "wrong-pin":
				catalog.ResultPin = catalog.SourcePin
			case "source":
				catalog.Source.Baseline.Revision = catalog.Source.Candidate.Revision
			case "wrong-trial":
				last.Binding.Trial = catalog.Result.Rows[0].Binding.Trial
				catalog.ResultPin = catalog.Result.Pin()
			}
			calls = 0
			// Act.
			r, err := e.load.Compare(t.Context(), catalog, e.store, policy())
			// Assert.
			if err == nil || r.Revision != "" || calls != 0 || e.calls != 0 || e.requests != 0 {
				t.Fatal(name, err)
			}
			if name == "missing" && !errors.Is(err, evaly.ErrCorrupt) {
				t.Fatal(err)
			}
		})
	}
}

type firstJudge struct{ calls int }

func (j *firstJudge) JudgePair(_ context.Context, _ evaly.PairRequest[answer]) (evaly.PairJudgment, error) {
	j.calls++
	return evaly.PairJudgment{Preferred: "A", Usage: evaly.Usage{Known: true, Units: 1}}, nil
}

func (e *example) retained(t *testing.T, b replay.Binding) evaly.Snapshot[answer] {
	t.Helper()
	s, err := evaly.LoadSavedView(t.Context(), e.store, b.ViewID, e.load.Input, e.load.Output, e.load.Reference)
	must(t, err)
	v, err := s.View()
	must(t, err)
	snapshot, err := evaly.SealSnapshot(v.Output, e.load.Output)
	must(t, err)
	return snapshot
}

func TestOrderBias(t *testing.T) {
	// Arrange.
	e := runPair(t, false)
	var calls int
	catalog := e.rescore(t, "independent", tone("replacement", .1, &calls))
	scores, err := e.load.Restore(t.Context(), e.source, catalog.SourcePin, catalog.Result, catalog.ResultPin, e.store)
	must(t, err)
	var units float64
	for _, a := range scores.Assessments {
		units += a.Grades[0].Usage.Units
	}
	var j firstJudge
	var pairs [][2]evaly.Snapshot[answer]
	for i, row := range e.source.Baseline.Rows {
		other := e.source.Candidate.Rows[i]
		if row.Case != other.Case || row.CaseRevision != other.CaseRevision || row.Repeat != other.Repeat {
			t.Fatal(row, other)
		}
		pairs = append(pairs, [2]evaly.Snapshot[answer]{e.retained(t, row), e.retained(t, other)})
	}
	// Act.
	var additional float64
	var biases, decisions int
	for _, p := range pairs {
		check := evaly.CheckPair(t.Context(), &j, "Prefer the clearer explanation", p[0], p[1])
		if check.Disagreement {
			biases++
		}
		decisions += check.Reviewed
		additional += check.Forward.Usage.Units + check.Reverse.Usage.Units
	}
	// Assert.
	t.Logf(
		"independent=%d units=%.0f extra decisions=%d units=%.0f disagreements=%d",
		calls,
		units,
		decisions,
		additional,
		biases,
	)
	if calls != 12 || units != 12 || j.calls != 12 || decisions != 12 || additional != 12 || biases != 6 ||
		e.requests != 0 {
		t.Fatal("order check")
	}
}
