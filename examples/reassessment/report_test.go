package reassessment_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/replay"
)

type question struct{ Period string }
type answer struct{ Period, Revision, Explanation string }
type runConfig = evaly.RunConfig[question, answer, int, int]
type gradingView = evaly.View[question, answer, int]
type judge = evaly.GraderFunc[question, answer, int]
type grader = evaly.Grader[question, answer, int]
type loader = replay.Loader[question, answer, int]

type example struct {
	dir             string
	load            loader
	store           *evaly.FileStore
	calls, requests int
	source          replay.Source
	original        evaly.Comparison
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func policy() evaly.ComparisonPolicy {
	return evaly.ComparisonPolicy{
		Version:       evaly.ComparisonPolicyVersion,
		ObjectiveKind: evaly.NumericObjectiveKind,
		Objective: evaly.ObjectiveIdentity{
			ID:                  "tone",
			Revision:            "1",
			SourceGrader:        "review",
			SourceMetric:        "tone",
			Unit:                "score",
			ScaleRevision:       "one",
			Maximum:             1,
			Direction:           "higher",
			EligibilityRevision: evaly.AllDeclaredEligibility,
			MissingnessRevision: evaly.AllRepeatsRequiredMissingness,
			AggregationRevision: "repeat-mean-case-mean-v1",
		},
		Gate: evaly.GatePolicy{
			Revision:               "tone-gate",
			MinimumMatchedCases:    1,
			MinimumCoverage:        1,
			MinimumMatchedCoverage: 1,
			QualityThreshold:       .9,
			BootstrapSamples:       100,
			Seed:                   42,
		},
	}
}

func tone(model string, value float64, calls *int) judge {
	return judge{
		Identity: evaly.GraderRevision{ID: "review", Implementation: "local", Rubric: "tone-v1", Model: model},
		Evaluate: func(_ context.Context, v gradingView) (evaly.Grade, error) {
			*calls++
			g := evaly.Grade{Usage: evaly.Usage{Known: true, Units: 1}}
			if v.Output.Period != v.Case.Input.Period || v.Output.Revision == "" {
				g.Status = evaly.InsufficientEvidence
				g.Reasons = []string{"report_unavailable"}
				return g, nil
			}
			g.Status = evaly.Scored
			g.Metrics = []evaly.Metric{
				{Name: "tone", Unit: "score", ScaleRevision: "one", Value: value, Maximum: 1, Direction: "higher"},
			}
			return g, nil
		},
	}
}

func (e *example) run(t *testing.T, id string, missing bool, rows *[]replay.Binding) runConfig {
	t.Helper()
	var cases []evaly.Case[question, int]
	for i := 1; i <= 6; i++ {
		period := fmt.Sprintf("2026-%02d", i)
		cases = append(cases, evaly.Case[question, int]{ID: period, Input: question{period}})
	}
	ds, err := (evaly.DatasetDraft[question, int]{Cases: cases, Selection: "all"}).Seal(e.load.Input, e.load.Reference)
	must(t, err)
	c := runConfig{
		ID:          id,
		Dataset:     ds,
		OutputCodec: e.load.Output,
		Plan: evaly.RunPlan{
			Repeats:         1,
			Concurrency:     1,
			Timeout:         10 * time.Second,
			CleanupTimeout:  time.Second,
			MaxAttempts:     1,
			AssertionPolicy: "all",
		},
		Provenance: evaly.Provenance{Target: id, Model: "stub", Prompt: "explain", Tools: "none", Policy: "v1"},
		Lifecycle: evaly.LifecycleFuncs[int]{
			IdentityValue: evaly.LifecycleIdentity{Fixture: "v1", Reset: "v1", Isolation: evaly.Isolated},
			PrepareFunc:   func(context.Context, string) (int, error) { return 0, nil },
			ResetFunc:     func(context.Context, int) error { return nil },
			CleanupFunc:   func(context.Context, int) error { return nil },
		},
		Capture: evaly.CaptureConfig{
			Policy:        evaly.FieldPolicy{ID: "permitted", Allowed: map[string][]string{"trial": {}}},
			KnownKinds:    []string{"trial"},
			RequiredKinds: []string{"trial"},
			MaxEvents:     1,
			MaxBytes:      2048,
		},
		ProjectionRevision: "variance-v1",
		Graders:            []grader{tone("original", 1, new(int))},
	}
	// Concurrency is one per side. Only the original target can fetch a report.
	attempts := map[string]replay.Attempt{}
	c.Target = evaly.TargetFunc[question, answer, int](
		func(ctx context.Context, q question, trial evaly.TrialContext[int]) (evaly.TargetResult[answer], error) {
			e.calls++
			e.requests++
			out := answer{q.Period, "report-" + q.Period, "Two extra shifts raised payroll. " + id}
			if missing && q.Period == "2026-06" {
				out.Revision = ""
			}
			key := replay.Correlation(e.load.Tenant, id, trial.ID)
			attempts[key] = replay.Attempt{Run: id, Trial: trial.ID, Repeat: trial.Repeat, Attempt: trial.Attempt}
			err := trial.Evidence.Record(
				ctx,
				evaly.Event{Version: 1, Sequence: 1, Kind: "trial", CorrelationID: key, Payload: []byte("{}")},
			)
			return evaly.TargetResult[answer]{Output: out, Usage: evaly.Usage{Known: true}}, err
		},
	)
	c.Project = func(ctx context.Context, cs evaly.Case[question, int], out answer, ev evaly.EvidenceRecord) (gradingView, error) {
		v := gradingView{Case: cs, Output: out, Evidence: ev}
		if len(ev.Events) != 1 {
			return v, evaly.ErrIncomplete
		}
		s, err := evaly.SaveView(v, c.ProjectionRevision, e.load.Input, e.load.Output, e.load.Reference)
		if err != nil {
			return v, err
		}
		b, err := replay.Retain(ctx, e.store, e.load.Tenant, attempts[ev.Events[0].CorrelationID], s)
		if err == nil {
			*rows = append(*rows, b)
		}
		return v, err
	}
	return c
}

func runPair(t *testing.T, missing bool) *example {
	t.Helper()
	e := &example{dir: t.TempDir()}
	e.reopen(t)
	e.load = loader{
		Tenant:    "example",
		Store:     e.store,
		Input:     evaly.JSONCodec[question]{ID: "question", Version: "1"},
		Output:    evaly.JSONCodec[answer]{ID: "answer", Version: "1"},
		Reference: evaly.JSONCodec[int]{ID: "ref", Version: "1"},
		Permit:    func(context.Context, replay.Binding) (bool, error) { return true, nil },
	}
	var left, right []replay.Binding
	x, y, err := evaly.RunPaired(
		t.Context(),
		e.run(t, "base", false, &left),
		e.run(t, "candidate", missing, &right),
		"variance",
	)
	must(t, err)
	must(t, evaly.SaveExperiment(t.Context(), e.store, x))
	must(t, evaly.SaveExperiment(t.Context(), e.store, y))
	e.source, err = replay.Seal(e.load.Tenant, x, y, left, right)
	must(t, err)
	objective, err := policy().Resolve()
	must(t, err)
	e.original, err = evaly.Compare(x, y, objective, policy().Gate)
	must(t, err)
	env, err := evaly.NewEnvelope("comparison", "original", e.original)
	must(t, err)
	must(t, e.store.Put(t.Context(), env))
	if e.calls != 12 || e.requests != 12 {
		t.Fatal("unexpected target count")
	}
	t.Logf("RunPaired target=%d report_reads=%d original=%s", e.calls, e.requests, e.original.Verdict)
	e.calls, e.requests = 0, 0
	e.reopen(t)
	return e
}

func (e *example) reopen(t *testing.T) {
	t.Helper()
	store, err := evaly.OpenFileStore(e.dir)
	must(t, err)
	e.store = store
	e.load.Store = store
}

func (e *example) rescore(t *testing.T, job string, g judge) replay.Catalog {
	t.Helper()
	pin := e.source.Pin()
	batch, err := e.load.Prepare(t.Context(), e.source, pin, []grader{g})
	must(t, err)
	r, err := batch.Score(t.Context(), job, e.store)
	must(t, err)
	return replay.Catalog{Source: e.source, SourcePin: pin, Result: r, ResultPin: r.Pin()}
}

func (e *example) originals(t *testing.T) map[string][]byte {
	t.Helper()
	all := map[string][]byte{}
	ids := []string{"base", "candidate", "original"}
	for _, side := range []replay.Side{e.source.Baseline, e.source.Candidate} {
		for _, b := range side.Rows {
			ids = append(ids, b.ViewID)
		}
	}
	for _, id := range ids {
		raw, err := os.ReadFile(filepath.Join(e.dir, id+".json"))
		must(t, err)
		all[id] = raw
	}
	return all
}

func TestReassessment(t *testing.T) {
	// Arrange.
	e := runPair(t, false)
	before := e.originals(t)
	var calls int
	newJudge := tone("replacement", .1, &calls)
	complete := e.rescore(t, "all", newJudge)
	if calls != 12 {
		t.Fatal(calls)
	}
	t.Logf("rescore judge=%s calls=%d target=%d", newJudge.Identity.Model, calls, e.calls)
	e.load.Permit = func(_ context.Context, b replay.Binding) (bool, error) {
		return b.Run != "candidate" || b.Case != "2026-06", nil
	}
	partial := e.rescore(t, "without-june", newJudge)
	if calls != 23 {
		t.Fatal(calls)
	}
	calls = 0
	indexPath := filepath.Join(e.dir, "published-index")
	sourcePath := filepath.Join(e.dir, "source-index")
	writeIndex(t, indexPath, complete.Result)
	writeIndex(t, sourcePath, complete.Source)
	// Act.
	full, err := e.load.Compare(t.Context(), complete, e.store, policy())
	must(t, err)
	e.reopen(t)
	reloaded := replay.Catalog{SourcePin: complete.SourcePin, ResultPin: complete.ResultPin}
	readIndex(t, sourcePath, complete.SourcePin, &reloaded.Source)
	readIndex(t, indexPath, complete.ResultPin, &reloaded.Result)
	again, err := e.load.Compare(t.Context(), reloaded, e.store, policy())
	must(t, err)
	gap, err := e.load.Compare(t.Context(), partial, e.store, policy())
	must(t, err)
	// Assert.
	if e.original.Verdict != evaly.GatePass || full.Metrics.Verdict != evaly.GateFail ||
		full.Metrics.MatchedCandidateMean != .1 ||
		full.Revision == "" || full.Revision != again.Revision ||
		full.Baseline != e.original.Baseline ||
		full.Candidate != e.original.Candidate ||
		full.SourcePin != complete.SourcePin ||
		full.ResultPin != complete.ResultPin ||
		full.Policy != policy() {
		t.Fatal(full)
	}
	if gap.Metrics.Verdict != evaly.GateInconclusive || gap.Metrics.MatchedCases != 5 ||
		gap.Metrics.MatchedEligible != 6 ||
		gap.Metrics.CandidateAggregate.Excluded[0].Reason != "forbidden" ||
		gap.Revision == full.Revision {
		t.Fatal(gap)
	}
	if e.calls != 0 || e.requests != 0 || calls != 0 {
		t.Fatal(e.calls, e.requests, calls)
	}
	for id, b := range e.originals(t) {
		if !bytes.Equal(before[id], b) {
			t.Fatal(id)
		}
	}
	t.Logf(
		"variance-reassessment %s complete=%s gap=%s %d/%d target=%d judge=%d report_reads=%d",
		full.Revision,
		full.Metrics.Verdict,
		gap.Metrics.Verdict,
		gap.Metrics.MatchedCases,
		gap.Metrics.MatchedEligible,
		e.calls,
		calls,
		e.requests,
	)
}

func writeIndex[T interface{ Pin() string }](t *testing.T, path string, value T) {
	t.Helper()
	data, err := json.Marshal(value)
	must(t, err)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(t, err)
	_, err = f.Write(data)
	must(t, err)
	must(t, f.Sync())
	must(t, f.Close())
}

func readIndex[T interface{ Pin() string }](t *testing.T, path, pin string, out *T) {
	t.Helper()
	raw, err := os.ReadFile(path)
	must(t, err)
	must(t, json.Unmarshal(raw, out))
	canonical, err := json.Marshal(*out)
	must(t, err)
	if !bytes.Equal(canonical, raw) || (*out).Pin() != pin {
		t.Fatal("unexpected index")
	}
}
