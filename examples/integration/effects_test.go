package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/effects"
)

func TestDuplicateIngress(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	// Act.
	p, err := botPair(ctx, true)
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	if p.allow() || len(p.candidate.observations) != 6 || len(p.candidate.rows) != 6 || !p.base.ready() {
		t.Fatal("wrong admission or journal size")
	}
	for _, c := range []evaly.Comparison{p.quality, p.accuracy} {
		t.Log(c.Objective.ID, c.Verdict, c.MatchedCases, c.MatchedEligible)
		if c.Verdict != evaly.GateInconclusive || c.MatchedCases != 5 || c.MatchedEligible != 6 ||
			c.CandidateAggregate.TargetFailures != 1 ||
			c.MatchedCandidateMean != 1 {
			t.Fatal(evaly.Report(c))
		}
	}
	trials := p.candidate.experiment.Record().Trials
	duplicates := 0
	for i, row := range p.candidate.rows {
		tr := trials[i]
		item := p.candidate.observations[p.candidate.rows[i].Key]
		verifyRow(t, row, p.candidate.experiment.Revision(), tr, item.ref)
		if tr.CaseID != "duplicate-ingress" {
			if row.Finding.Outcome != effects.Compliant {
				t.Fatal(row)
			}
			continue
		}
		duplicates++
		t.Log(row.Key.TrialID, row.Finding.Outcome, item.value)
		if tr.Status != evaly.TargetError || len(tr.Grades) != 0 ||
			item.value != (delivery{inputs: 2, sent: 2, leads: 1, terminal: false}) ||
			row.Finding.Outcome != effects.Violation ||
			evaly.CompleteFor(tr.Evidence, "receipt") {
			t.Fatal(row, tr.Status, item)
		}
	}
	if duplicates != 1 {
		t.Fatal(duplicates)
	}
}

func verifyRow(t *testing.T, row effects.Row, rev string, tr evaly.TrialRecord, ref uint64) {
	t.Helper()
	want := effects.Key{
		ExperimentRevision: rev,
		TrialID:            tr.ID,
		CaseID:             tr.CaseID,
		Repeat:             tr.Repeat,
		Attempt:            tr.Attempt,
	}
	if row.Key != want || ref == 0 || row.Finding.Reference != ref || row.Reason == "" {
		t.Fatal(row, want)
	}
}

func TestAuditPathAndPartialCoverage(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	policy := evaly.GatePolicy{
		Revision:               "two-of-three",
		MinimumMatchedCases:    2,
		MinimumMatchedCoverage: 2.0 / 3,
		MinimumCoverage:        2.0 / 3,
		QualityThreshold:       1,
		BootstrapSamples:       100,
	}
	// Act.
	p, err := balancePair(ctx)
	if err != nil {
		t.Fatal(err)
	}
	partial, err := evaly.Compare(p.base.experiment, p.candidate.experiment, acceptance(), policy)
	// Assert.
	if err != nil || partial.Verdict != evaly.GatePass || partial.MatchedCases != 2 || partial.MatchedEligible != 3 ||
		partial.MatchedCandidateMean != 1 ||
		partial.CandidateAggregate.TargetFailures != 1 ||
		p.quality.Verdict != evaly.GateInconclusive ||
		p.allow() {
		t.Fatal(err, evaly.Report(partial))
	}
	t.Log(partial.MatchedCandidateMean, partial.MatchedCases, partial.Verdict, p.quality.Verdict)
	if len(p.candidate.observations) != 3 || len(p.candidate.rows) != 3 {
		t.Fatal("missing balance changes")
	}
	for i, tr := range p.candidate.experiment.Record().Trials {
		item := p.candidate.observations[p.candidate.rows[i].Key]
		row := p.candidate.rows[i]
		verifyRow(t, row, p.candidate.experiment.Revision(), tr, item.ref)
		t.Log(tr.CaseID, tr.Status, item.value)
		if row.Finding.Outcome != effects.Compliant || item.value.before != 10 || item.value.after != 110 ||
			item.value.reversed != (tr.CaseID == "reverse") ||
			(tr.Status == evaly.TargetError) != (tr.CaseID == "interrupted") {
			t.Fatal(row, item)
		}
	}
}

func TestHostGate(t *testing.T) {
	// Arrange.
	p, err := botPair(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	// Act.
	allowed := p.allow()
	// Assert.
	if !allowed {
		t.Fatal(p.quality.Verdict, p.accuracy.Verdict, p.base.ready(), p.candidate.ready())
	}
	for name, change := range map[string]func(*pairReport[delivery]){
		"quality":   func(x *pairReport[delivery]) { x.quality.Verdict = evaly.GateFail },
		"accuracy":  func(x *pairReport[delivery]) { x.accuracy.Verdict = evaly.GateFail },
		"coverage":  func(x *pairReport[delivery]) { x.accuracy.MatchedCoverage = 0.9 },
		"unknown":   func(x *pairReport[delivery]) { x.candidate.rows[0].Finding.Outcome = effects.Unknown },
		"violation": func(x *pairReport[delivery]) { x.base.rows[0].Finding.Outcome = effects.Violation },
		"foreign":   func(x *pairReport[delivery]) { x.candidate.rows[0] = x.base.rows[0] },
		"missing":   func(x *pairReport[delivery]) { x.candidate.rows = x.candidate.rows[1:] },
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			sample := p
			sample.base.rows = append([]effects.Row(nil), p.base.rows...)
			sample.candidate.rows = append([]effects.Row(nil), p.candidate.rows...)
			change(&sample)
			// Act.
			ok := sample.allow()
			// Assert.
			if ok {
				t.Fatal("accepted")
			}
		})
	}
}

func TestJournalRead(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	p, err := botPair(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	x := p.candidate.experiment
	data := p.candidate.observations
	item := data[p.candidate.rows[0].Key]
	item.value = delivery{}
	data[p.candidate.rows[0].Key] = item
	check := data.reader(checkBot)
	// Act.
	rows, err := effects.AuditEffects(ctx, x, check)
	_, wrong := check(ctx, p.base.rows[0].Key)
	// Assert.
	if err != nil || wrong == nil || rows[0].Finding.Outcome != effects.Unknown || rows[0].Reason != "insufficient" ||
		rows[1].Finding.Outcome != effects.Compliant {
		t.Fatal(err, wrong, rows)
	}
}

func TestSetupAndReadFailure(t *testing.T) {
	// Arrange.
	ref := 1
	data, err := (evaly.DatasetDraft[request, int]{Selection: "all", Cases: []evaly.Case[request, int]{{ID: "again", Input: request{Inputs: []int{1}}, Reference: &ref}}}).Seal(
		evaly.JSONCodec[request]{ID: "request", Version: "1"},
		evaly.JSONCodec[int]{ID: "expected", Version: "1"},
	)
	if err != nil {
		t.Fatal(err)
	}
	var j journal[delivery]
	c := hostConfig("retry", data, botTarget(&j, false))
	c.Plan.Concurrency = 1
	c.Plan.Repeats = 2
	resets := 0
	c.Lifecycle = retryLifecycle(c, &resets)
	x, err := evaly.Run(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	reader := j.bind(x).reader(checkBot)
	// Act.
	rows, err := effects.AuditEffects(
		t.Context(),
		x,
		func(ctx context.Context, k effects.Key) (effects.Finding, error) {
			calls++
			if calls == 1 {
				return effects.Finding{Outcome: effects.Compliant, Reference: 42}, errors.New("private")
			}
			return reader(ctx, k)
		},
	)
	// Assert.
	if err != nil || len(rows) != 3 || calls != 2 || len(j.entries) != 2 {
		t.Fatal(err, rows, calls)
	}
	for i, row := range rows {
		tr := x.Record().Trials[i]
		if row.Key.TrialID != tr.ID || row.Key.Attempt != tr.Attempt || row.Key.Repeat != tr.Repeat ||
			strings.Contains(row.Reason, "private") {
			t.Fatal(row)
		}
	}
	if rows[0].Finding.Outcome != effects.NotRun || rows[0].Finding.Reference != 0 || rows[1].Reason != "read_failed" ||
		rows[1].Finding.Outcome != effects.Unknown ||
		rows[1].Finding.Reference != 0 ||
		rows[2].Finding.Outcome != effects.Compliant {
		t.Fatal(rows)
	}
}

func retryLifecycle(c config, resets *int) evaly.LifecycleFuncs[*sandbox] {
	return evaly.LifecycleFuncs[*sandbox]{
		IdentityValue: c.Lifecycle.Identity(),
		PrepareFunc:   c.Lifecycle.Prepare,
		CleanupFunc:   c.Lifecycle.Cleanup,
		ResetFunc: func(context.Context, *sandbox) error {
			*resets++
			if *resets == 1 {
				return evaly.ErrIncomplete
			}
			return nil
		},
	}
}

func TestAuditCancellation(t *testing.T) {
	// Arrange.
	p, err := botPair(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	x := p.candidate.experiment
	// Act.
	rows, err := effects.AuditEffects(ctx, x, func(context.Context, effects.Key) (effects.Finding, error) {
		calls++
		if calls == 2 {
			cancel()
		}
		return effects.Finding{Outcome: effects.Violation, Reference: 1}, nil
	})
	// Assert.
	if !errors.Is(err, context.Canceled) || calls != 2 || len(rows) != 6 ||
		rows[0].Finding.Outcome != effects.Violation {
		t.Fatal(rows, err, calls)
	}
	for i, row := range rows[1:] {
		if row.Key != p.candidate.rows[i+1].Key || row.Finding.Outcome != effects.Unknown || row.Reason != "cancelled" {
			t.Fatal(row)
		}
	}
}

func TestInvalidFindings(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	p, err := botPair(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	x := p.candidate.experiment
	check := func(_ context.Context, k effects.Key) (effects.Finding, error) {
		switch k.CaseID {
		case "first":
			return effects.Finding{Outcome: effects.Compliant}, nil
		case "second":
			return effects.Finding{Outcome: effects.NotRun, Reference: 1}, nil
		default:
			return effects.Finding{Outcome: "private", Reference: 2}, nil
		}
	}
	// Act.
	rows, err := effects.AuditEffects(ctx, x, check)
	_, badExperiment := effects.AuditEffects(ctx, evaly.Experiment{}, check)
	_, badCheck := effects.AuditEffects(ctx, x, nil)
	// Assert.
	if err != nil || len(rows) != 6 || !errors.Is(badExperiment, evaly.ErrInvalid) ||
		!errors.Is(badCheck, evaly.ErrInvalid) {
		t.Fatal(err, badExperiment, badCheck)
	}
	for i, row := range rows {
		want := "invalid_finding"
		if i == 0 {
			want = "missing_reference"
		}
		if row.Finding.Outcome != effects.Unknown || row.Finding.Reference != 0 || row.Reason != want {
			t.Fatal(row)
		}
	}
}

func TestHostFindings(t *testing.T) {
	// Arrange.
	double := delivery{inputs: 2, sent: 2, leads: 1, terminal: true}
	gap := delivery{inputs: 2, sent: 0, leads: 1}
	short := change{before: 10, after: 90, amount: 100, terminal: true}
	// Act.
	duplicate, partial, mismatch := checkBot(double), checkBot(gap), checkBalance(short)
	// Assert.
	if duplicate != effects.Violation || partial != effects.Unknown || mismatch != effects.Violation {
		t.Fatal(duplicate, partial, mismatch)
	}
}

func TestRequiredSources(t *testing.T) {
	for _, fault := range []string{"receipt", "cleanup", "journal"} {
		t.Run(fault, func(t *testing.T) {
			// Arrange.
			ctx := t.Context()
			var j journal[delivery]
			c := faultConfig(t, &j, fault)
			// Act.
			x, err := evaly.Run(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			report, err := auditSide(ctx, x, &j, checkBot)
			rows := report.rows
			ready := report.ready()
			// Assert.
			tr := x.Record().Trials[0]
			if err != nil || ready || tr.Status != evaly.Completed || len(tr.Grades) != 1 ||
				tr.Grades[0].Status != evaly.Scored {
				t.Fatal(err, ready, tr.Status)
			}
			if (rows[0].Reason == "read_failed") != (fault == "journal") || healthy(tr) != (fault != "cleanup") ||
				hasReceipt(tr.Evidence) != (fault != "receipt") {
				t.Fatal(rows, tr.Cleanup)
			}
		})
	}
}

func faultConfig(t *testing.T, j *journal[delivery], fault string) config {
	t.Helper()
	ref := 1
	data, err := (evaly.DatasetDraft[request, int]{Selection: "all", Cases: []evaly.Case[request, int]{{ID: "solo", Input: request{Inputs: []int{1}}, Reference: &ref, RequiredEvidence: []string{"receipt"}}}}).Seal(
		evaly.JSONCodec[request]{ID: "request", Version: "1"},
		evaly.JSONCodec[int]{ID: "expected", Version: "1"},
	)
	if err != nil {
		t.Fatal(err)
	}

	c := hostConfig("single", data, func(ctx context.Context, in request, tr trial) (result, error) {
		tr.Environment.handle(in.Inputs[0], false)
		if fault != "journal" {
			j.save(
				tr.ID,
				delivery{
					inputs:   1,
					sent:     len(tr.Environment.messages),
					leads:    len(tr.Environment.leads),
					terminal: true,
				},
			)
		}
		if fault == "receipt" {
			return result{Output: reply{Accepted: true, Count: 1}, Usage: evaly.Usage{Known: true}}, nil
		}
		return respond(ctx, tr, 1)
	})
	if fault == "cleanup" {
		life := c.Lifecycle
		c.Lifecycle = evaly.LifecycleFuncs[*sandbox]{
			IdentityValue: life.Identity(),
			PrepareFunc:   life.Prepare,
			ResetFunc:     life.Reset,
			CleanupFunc:   func(context.Context, *sandbox) error { return evaly.ErrIncomplete },
		}
	}

	return c
}

func TestCancelAfterDelivery(t *testing.T) {
	// Arrange.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	build := func(j *journal[delivery], broken bool) handler {
		h := botTarget(j, broken)
		return func(call context.Context, in request, tr trial) (result, error) {
			out, err := h(call, in, tr)
			if broken {
				cancel()
			}
			return out, err
		}
	}
	ref := 1
	cases := []evaly.Case[request, int]{
		{
			ID:               "duplicate-ingress",
			Input:            request{Inputs: []int{1, 1}},
			Reference:        &ref,
			RequiredEvidence: []string{receiptKind},
		},
	}
	// Act.
	p, err := executePair(ctx, "bot", cases, build, true, checkBot)
	// Assert.
	if !errors.Is(err, context.Canceled) || p.allow() || len(p.base.rows) != 1 || len(p.candidate.rows) != 1 {
		t.Fatal(err, p.base.rows, p.candidate.rows)
	}
	row := p.candidate.rows[0]
	item := p.candidate.observations[row.Key]
	verifyRow(t, row, p.candidate.experiment.Revision(), p.candidate.experiment.Record().Trials[0], item.ref)
	if row.Finding.Outcome != effects.Violation || item.value.sent != 2 {
		t.Fatal(row, item)
	}
}

func TestCancelBeforePair(t *testing.T) {
	// Arrange.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// Act.
	p, err := botPair(ctx, true)
	// Assert.
	if !errors.Is(err, context.Canceled) || p.allow() {
		t.Fatal(err)
	}
	for _, s := range []side[delivery]{p.base, p.candidate} {
		if len(s.rows) != 6 || len(s.observations) != 0 {
			t.Fatal(s.rows)
		}
		for _, row := range s.rows {
			if row.Finding.Outcome != effects.NotRun {
				t.Fatal(row)
			}
		}
	}
}

func TestBothJournals(t *testing.T) {
	// Arrange.
	p, err := botPair(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	key := p.base.rows[0].Key
	item := p.base.observations[key]
	// Act.
	initial := p.allow()
	delete(p.base.observations, key)
	missing := p.allow()
	p.base.observations[key] = item
	p.candidate.rows[0].Finding.Reference++
	wrong := p.allow()
	// Assert.
	if !initial || missing || wrong {
		t.Fatal(initial, missing, wrong)
	}
}
