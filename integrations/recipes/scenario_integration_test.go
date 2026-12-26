//go:build integration

package recipes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/skosovsky/metry"
	"github.com/skosovsky/metry/genai"
	"github.com/skosovsky/metry/metrytest"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/effects"
	"github.com/skosovsky/evaly/integrations/recipes"
)

type scenario struct {
	request       reportRequest
	trial         evaly.TrialContext[*int]
	dir, revision string
	table         sheet
	model         *finance
	reverse       bool
	order         []string
	expected      contribution
	journal       publication
	record        evaly.ScenarioRecord
	failure       error
	link          recipes.OperationLink
}

func newScenario(t *testing.T, version, mode string, reverse bool) *scenario {
	t.Helper()
	sales, wages := int64(105000), int64(22000)
	model := octoberReport(mode)
	expected := model.answer
	if version == "r2" {
		wages = 21000
		expected = contribution{Source: "wages:oct:r2", Impact: -1000, Delta: 4000}
		model.answer = expected
	}
	tab := sheet{Month: october, Revision: version, Sales: &sales, Wages: &wages}
	switch mode {
	case "absent":
		tab.Wages = nil
	case "old":
		tab.Revision = "r2"
	case "header":
		tab.Month = ""
	}
	s := &scenario{model: model, dir: t.TempDir(), revision: version, table: tab, reverse: reverse, expected: expected}
	model.row = payrollRow{}
	model.sales = 0
	model.read = func(ctx context.Context) error {
		// Both orderings start inside the authorized handler, after batch validation.
		if !s.reverse {
			if err := s.readCell(ctx, "sales"); err != nil {
				return err
			}
		}
		return s.readCell(ctx, "wages")
	}
	model.compile = s.deliver
	return s
}

type reportRequest struct {
	Scope     string `json:"scope"`
	Period    string `json:"period"`
	Repeat    string `json:"repeat"`
	Revision  string `json:"revision"`
	Operation string `json:"operation"`
	Confirm   bool   `json:"confirm"`
}

type dialog struct {
	Period   string
	Answer   contribution
	Approved bool
}

func (s *scenario) Revision() string { return "finance-" + s.revision }

func (s *scenario) Step(ctx context.Context, d dialog, sc evaly.ScenarioContext) (dialog, string, bool, error) {
	switch sc.Step {
	case 0:
		return d, "which-period", false, nil
	case 1, 2:
		// The same clarification is idempotent. Both precede all reads.
		answer := s.request.Period
		if sc.Step == 2 {
			answer = s.request.Repeat
		}
		if answer != october || (d.Period != "" && d.Period != answer) {
			return d, "period", true, errPeriod
		}
		d.Period = answer
		return d, "clarified", false, nil
	case 3:
		return s.review(ctx, d)
	case 4:
		if !s.request.Confirm || d.Answer != s.expected || ctx.Err() != nil {
			return d, "denied", true, errReport
		}
		d.Approved = true
		s.journal = newPublication(s.dir, s.trial.ID, d.Answer)
		if err := s.journal.publish(ctx, s.model.mode == "lost"); err != nil {
			return d, "unconfirmed", true, err
		}
		return d, "published", true, nil
	default:
		return d, "unexpected", true, errReport
	}
}

func blockedReason(err error) string {
	switch {
	case errors.Is(err, errCell):
		return "missing_amount"
	case errors.Is(err, errVersion):
		return "wrong_revision"
	case errors.Is(err, errContext):
		return "missing_row"
	default:
		return "blocked"
	}
}

func (s *scenario) run(
	ctx context.Context,
	req reportRequest,
	tr evaly.TrialContext[*int],
) (evaly.TargetResult[contribution], error) {
	s.trial = tr
	if req.Scope != "finance" || req.Revision != s.revision || req.Operation != "lookup-oct" {
		return evaly.TargetResult[contribution]{}, errReport
	}
	s.request = req
	h, linkErr := metry.NewAsyncHandle(ctx)
	s.link = recipes.OperationLink{
		Handle: h,
		Permit: linkErr == nil && h.IsValid(),
		Key:    recipes.OperationKey{Scope: "finance", TrialID: tr.ID, ExperimentID: "october"},
	}
	codec := evaly.JSONCodec[dialog]{ID: "dialog", Version: "1"}
	out := evaly.JSONCodec[string]{ID: "step", Version: "1"}
	plan := evaly.ScenarioPlan{Mode: "replay", Seed: 1, MaxSteps: 5, Timeout: 5 * time.Second}
	s.record, s.failure = evaly.RunScenario(ctx, s, dialog{}, plan, codec, out)
	result, restoreErr := evaly.RestoreScenario(s.record, codec, out)
	if err := errors.Join(s.failure, restoreErr); err != nil {
		return evaly.TargetResult[contribution]{}, err
	}
	if !result.State.Approved ||
		!slices.Equal(result.Outputs, []string{"which-period", "clarified", "clarified", "review", "published"}) {
		return evaly.TargetResult[contribution]{}, errReport
	}
	return evaly.TargetResult[contribution]{Output: result.State.Answer, Usage: evaly.Usage{Known: true}}, nil
}

func (s *scenario) config(
	t *testing.T,
	p *metry.Provider,
) evaly.RunConfig[reportRequest, contribution, contribution, *int] {
	t.Helper()
	calls, released := 0, false
	base := config(t, "success", &calls, &released)
	req := reportRequest{
		Scope:     "finance",
		Period:    october,
		Repeat:    october,
		Revision:  s.revision,
		Operation: "lookup-oct",
		Confirm:   s.model.mode != "deny",
	}
	if s.model.mode == "conflict" {
		req.Repeat = "2026-09"
	}
	dataset, err := (evaly.DatasetDraft[reportRequest, contribution]{Selection: "october", Cases: []evaly.Case[reportRequest, contribution]{{ID: s.Revision(), Input: req, Reference: &s.expected}}}).Seal(
		evaly.JSONCodec[reportRequest]{ID: "request", Version: "1"},
		evaly.JSONCodec[contribution]{ID: "report", Version: "1"},
	)
	check(t, err)
	base.Plan.DispatchUnits = 0
	base.Plan.Timeout = 8 * time.Second
	base.Capture.Policy = evaly.FieldPolicy{
		ID:      "read-facts",
		Allowed: map[string][]string{"action": {"Key", "Dependency", "Period", "Snapshot", "Formula"}},
	}
	graders := make([]evaly.Grader[reportRequest, contribution, contribution], 0, 2)
	for _, name := range []string{"answer", "effects"} {
		graders = append(graders, evaly.GraderFunc[reportRequest, contribution, contribution]{
			Identity: evaly.GraderRevision{ID: name, Implementation: "host", Rubric: s.Revision()},
			Evaluate: func(_ context.Context, v evaly.View[reportRequest, contribution, contribution]) (evaly.Grade, error) {
				pass := v.Case.Reference != nil && v.Output == *v.Case.Reference
				if name == "effects" {
					rows, e := s.journal.receipts()
					pass = e == nil && len(rows) == 1 && rows[0] == s.journal.expected() &&
						len(v.Evidence.Events) == 2 &&
						evaly.CompleteFor(v.Evidence, "action")
				}
				return evaly.Grade{
					Status:     evaly.Scored,
					Usage:      evaly.Usage{Known: true},
					Assertions: []evaly.Assertion{{Name: name, Pass: pass}},
				}, nil
			},
		})
	}
	return evaly.RunConfig[reportRequest, contribution, contribution, *int]{
		ID:               "october",
		Dataset:          dataset,
		OutputCodec:      evaly.JSONCodec[contribution]{ID: "report", Version: "1"},
		Lifecycle:        base.Lifecycle,
		Capture:          base.Capture,
		CriticalEvidence: true,
		Plan:             base.Plan,
		Provenance: evaly.Provenance{
			Target:  s.Revision(),
			Unknown: []string{"model", "prompt", "tools", "policy"},
		},
		Target: evaly.TargetFunc[reportRequest, contribution, *int](
			func(ctx context.Context, n reportRequest, tr evaly.TrialContext[*int]) (evaly.TargetResult[contribution], error) {
				if p == nil {
					return s.run(ctx, n, tr)
				}
				call, span := p.SDK().TracerProvider.Tracer("host").Start(ctx, "report")
				defer span.End()
				return s.run(call, n, tr)
			},
		),
		ProjectionRevision: "safe",
		Graders:            graders,
		Project: func(_ context.Context, c evaly.Case[reportRequest, contribution], v contribution, e evaly.EvidenceRecord) (evaly.View[reportRequest, contribution, contribution], error) {
			return evaly.View[reportRequest, contribution, contribution]{Case: c, Output: v, Evidence: e}, nil
		},
	}
}

func TestIntegrationReportScenario(t *testing.T) {
	for _, version := range []string{"r2", "r3"} {
		for _, reverse := range []bool{true, false} {
			// Arrange.
			s := newScenario(t, version, "ok", reverse)
			p, mem := metrytest.NewTestProvider(t, metry.WithSampler(metry.AlwaysSample()))
			cfg := s.config(t, p)
			// Act.
			x, err := evaly.Run(t.Context(), cfg)
			check(t, err)
			fresh := newPublication(s.dir, s.trial.ID, s.expected)
			resumeErr := fresh.resume(t.Context())
			s.export(t, p, x)
			check(t, p.ForceFlush(t.Context()))
			// Assert.
			check(t, resumeErr)
			s.assertReport(t, x)
			spans := mem.GetSpans()
			if len(spans) != 3 || spans[0].Name != "report" {
				t.Fatal("report spans", len(spans))
			}
			for _, v := range spans[1:] {
				if v.Parent.IsValid() || len(v.Links) != 1 || !v.Links[0].SpanContext.Equal(spans[0].SpanContext) {
					t.Fatal("missing operation link")
				}
			}
		}
	}
}

func (s *scenario) export(t *testing.T, p *metry.Provider, x evaly.Experiment) {
	t.Helper()
	tracker, err := genai.NewTrackerFromProvider(p)
	check(t, err)
	registry := recipes.LocalRegistry{Recorder: tracker.EvaluationRecorder()}
	s.link.Key.Revision = x.Revision()
	sink := recipes.EvaluationSink{
		Policy:       "safe",
		BindDelivery: registry.BindDelivery,
		DeliverOne:   registry.Deliver,
		Correlation: &recipes.Correlation{
			Scope:  "finance",
			Lookup: func(context.Context, recipes.OperationKey) (*recipes.OperationLink, error) { return &s.link, nil },
		},
		Project: func(_ context.Context, v recipes.EvaluationRecord) (recipes.EvaluationRecord, error) {
			v.Evaluation.Association = genai.EvaluationAssociation{}
			return v, nil
		},
	}
	env, err := evaly.NewEnvelope("experiment", x.ID(), x.Record())
	check(t, err)
	check(t, sink.Deliver(t.Context(), evaly.DeliveryRecord{ObservationID: "finance", Artifact: env}))
}

func (s *scenario) assertReport(t *testing.T, x evaly.Experiment) {
	t.Helper()
	tr := x.Record().Trials[0]
	passed, scored := evaly.AssertionOutcome(tr.Grades, "all")
	if tr.Status != evaly.Completed || tr.GradingState != "complete" || len(tr.SkippedGraders) != 0 ||
		tr.Cleanup.State != "completed" ||
		len(tr.Grades) != 2 ||
		!passed ||
		!scored ||
		s.failure != nil {
		t.Fatal(tr.Status, tr.Reason, s.failure, tr.Grades)
	}
	order := []string{"sales", "wages"}
	if s.reverse {
		slices.Reverse(order)
	}
	if !slices.Equal(s.order, order) || len(tr.Evidence.Events) != 2 || s.model.turns != 2 || s.model.reads != 1 ||
		s.model.calls != 1 {
		t.Fatal(s.order, s.model.turns, s.model.reads)
	}
	for i, v := range tr.Evidence.Events {
		var fact readFact
		check(t, json.Unmarshal(v.Payload, &fact))
		if fact.Key != order[i]+":oct:"+s.revision || fact.Period != october || fact.Snapshot != s.revision ||
			fact.Dependency != "profit" ||
			fact.Formula != "sales-minus-payroll-v1" ||
			v.CorrelationID != tr.ID {
			t.Fatal(fact)
		}
	}
	for _, row := range s.rows() {
		if !bytes.Contains(s.model.second, []byte(row.Content)) {
			t.Fatal("missing compiled context")
		}
	}
	fresh := newPublication(s.dir, tr.ID, s.expected)

	rows, err := fresh.receipts()
	check(t, err)
	if len(rows) != 1 || rows[0] != fresh.expected() {
		t.Fatal(rows)
	}
}

func TestIntegrationBlockedReport(t *testing.T) {
	for mode, want := range map[string]error{"conflict": errPeriod, "deny": errReport, "absent": errCell, "old": errVersion, "drop": errContext, "stale": errVersion, "evict": errContext, "header": errPeriod, "mutation": errReport} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			s := newScenario(t, "r3", mode, false)
			p, _ := metrytest.NewTestProvider(t)
			// Act.
			x, err := evaly.Run(t.Context(), s.config(t, p))
			check(t, err)
			_, readErr := newPublication(s.dir, s.trial.ID, s.expected).receipts()
			// Assert.
			tr := x.Record().Trials[0]
			reasons := map[string]string{
				"absent":   "missing_amount",
				"old":      "wrong_revision",
				"drop":     "missing_row",
				"stale":    "wrong_revision",
				"evict":    "missing_row",
				"header":   "period",
				"conflict": "period",
				"deny":     "denied",
				"mutation": "blocked",
			}
			var reason string
			check(t, json.Unmarshal(s.record.Outputs[len(s.record.Outputs)-1], &reason))
			if reason != reasons[mode] || (mode == "conflict" && len(s.order) != 0) {
				t.Fatal(reason, s.order)
			}
			if !errors.Is(s.failure, want) || !errors.Is(readErr, os.ErrNotExist) ||
				!blockedTrial(tr, evaly.TargetError) {
				t.Fatal(s.failure, readErr, tr.Status)
			}
		})
	}
}

func TestIntegrationFailedPublicationAudit(t *testing.T) {
	// Arrange.
	s := newScenario(t, "r3", "lost", true)
	p, _ := metrytest.NewTestProvider(t)
	// Act.
	x, err := evaly.Run(t.Context(), s.config(t, p))
	check(t, err)
	tr := x.Record().Trials[0]
	fresh := newPublication(s.dir, tr.ID, s.expected)
	audit, err := effects.AuditEffects(t.Context(), x, func(_ context.Context, k effects.Key) (effects.Finding, error) {
		if k.ExperimentRevision != x.Revision() || k.TrialID != tr.ID || k.CaseID != tr.CaseID ||
			k.Repeat != tr.Repeat ||
			k.Attempt != tr.Attempt {
			return effects.Finding{}, errReport
		}
		rows, e := fresh.receipts()
		if e != nil || len(rows) != 1 || rows[0] != fresh.expected() {
			return effects.Finding{}, errReport
		}
		return effects.Finding{Outcome: effects.Compliant, Reference: 1}, nil
	})
	check(t, err)
	check(t, fresh.resume(t.Context()))
	rows, err := fresh.receipts()
	check(t, err)
	// Assert.
	if s.failure == nil || !blockedTrial(tr, evaly.TargetError) || len(rows) != 1 || len(audit) != 1 ||
		audit[0].Finding.Outcome != effects.Compliant {
		t.Fatal(tr.Status, s.failure, audit, rows)
	}
}

func (s *scenario) review(ctx context.Context, d dialog) (dialog, string, bool, error) {
	if d.Period != s.table.Month {
		return d, "period", true, errPeriod
	}
	call, cancel := context.WithCancel(ctx)
	defer cancel()
	if s.model.cancel == nil {
		s.model.cancel = cancel
	}
	v, err := s.model.query(call)
	if err != nil {
		return d, blockedReason(err), true, err
	}
	d.Answer = v
	return d, "review", false, nil
}

func TestIntegrationAdmissionBeforeCells(t *testing.T) {
	for _, mode := range []string{"denied", "outside", "month", "extra", "second", "early", "pause"} {
		t.Run(mode, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				// Arrange.
				s := newScenario(t, "r3", mode, reverse)
				p, _ := metrytest.NewTestProvider(t)
				ctx, cancel := context.WithCancel(t.Context())
				s.model.cancel = cancel
				want := evaly.TargetError
				if mode == "early" {
					want = evaly.Cancelled
				}
				cfg := s.config(t, p)
				// Act.
				x, err := evaly.Run(ctx, cfg)
				cancel()
				_, readErr := newPublication(s.dir, s.trial.ID, s.expected).receipts()
				// Assert.
				check(t, err)
				tr := x.Record().Trials[0]
				if s.failure == nil || len(s.order) != 0 || s.model.reads != 0 || len(tr.Evidence.Events) != 0 ||
					!blockedTrial(tr, want) ||
					!errors.Is(readErr, os.ErrNotExist) {
					t.Fatal(mode, s.order, tr.Status, readErr, s.failure)
				}
			}
		})
	}
}

func TestIntegrationReportWithoutSpan(t *testing.T) {
	// Arrange.
	s := newScenario(t, "r3", "ok", true)
	cfg := s.config(t, nil)
	// Act.
	x, err := evaly.Run(t.Context(), cfg)
	// Assert.
	check(t, err)
	if s.link.Permit {
		t.Fatal("unexpected link")
	}
	s.assertReport(t, x)
}

func TestIntegrationLateReportCancellation(t *testing.T) {
	// Arrange.
	s := newScenario(t, "r3", "late", false)
	ctx, cancel := context.WithCancel(t.Context())
	s.model.cancel = cancel
	cfg := s.config(t, nil)
	// Act.
	x, err := evaly.Run(ctx, cfg)
	cancel()
	_, readErr := newPublication(s.dir, s.trial.ID, s.expected).receipts()
	// Assert.
	check(t, err)
	tr := x.Record().Trials[0]
	if !errors.Is(s.failure, context.Canceled) || s.model.turns != 2 || len(s.order) != 2 ||
		!blockedTrial(tr, evaly.Cancelled) ||
		!errors.Is(readErr, os.ErrNotExist) {
		t.Fatal(s.failure, s.order, tr.Status, readErr)
	}
}

func blockedTrial(tr evaly.TrialRecord, want evaly.TrialStatus) bool {
	return tr.Status == want && tr.GradingState == "partial" && len(tr.Grades) == 0 && len(tr.SkippedGraders) == 2 &&
		tr.Cleanup.State == "completed"
}
