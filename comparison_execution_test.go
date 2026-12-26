package evaly_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/skosovsky/evaly"
)

func TestAuditPartial(t *testing.T) {
	for _, limit := range []float64{2, 4} {
		t.Run("budget", func(t *testing.T) {
			// Arrange.
			c := config(t, 4)
			c.Plan.Concurrency = 1
			original := c.Graders[0]
			c.Graders[0] = evaly.GraderFunc[input, int, int]{
				Identity: original.Revision(),
				Evaluate: func(ctx context.Context, v evaly.View[input, int, int]) (evaly.Grade, error) {
					if v.Case.ID == "b" {
						return evaly.Grade{Usage: evaly.Usage{Known: true}}, errors.New("private judge failure")
					}
					return original.Grade(ctx, v)
				},
			}
			budget, err := evaly.NewMemoryBudget(limit)
			if err != nil {
				t.Fatal(err)
			}
			c.Budget = budget
			o := evaly.AssertionObjective{ID: "audit", Revision: "v1", Policy: "all"}
			// Act.
			exp, err := evaly.Run(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			r, err := evaly.Compare(exp, exp, o, measurementPolicy())
			again, repeatErr := evaly.Compare(exp, exp, o, measurementPolicy())
			// Assert.
			if err != nil || repeatErr != nil || r.Revision == "" || r.Revision != again.Revision ||
				budget.Used() != limit {
				t.Fatal(err, repeatErr, budget.Used())
			}
			checkPartial(t, r, limit)
			checkExecutionCounts(t, r, limit)
		})
	}
}

func checkPartial(t *testing.T, r evaly.Comparison, limit float64) {
	t.Helper()
	report := evaly.Report(r)
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw)+report, "private judge failure") ||
		r.BaselineAggregate.GraderFailures != 1 ||
		r.CandidateAggregate.GraderFailures != 1 {
		t.Fatal(err, report)
	}
	if limit == 2 {
		if r.Verdict != evaly.GateInvalid || r.MatchedMeansAvailable || r.Uncertainty != nil ||
			strings.Count(report, "invalid_comparison") != 1 ||
			strings.Contains(report, "scored 0/0") {
			t.Fatal(report)
		}
		for _, want := range []string{"matched unavailable", "coverage unavailable", "interval unavailable", "baseline mean unavailable", "candidate mean unavailable", "delta unavailable"} {
			if !strings.Contains(report, want) {
				t.Fatal(want, report)
			}
		}
	} else if r.MatchedCases != 3 || r.MatchedEligible != 4 || r.MatchedCoverage != 0.75 || r.MatchedCandidateMean != 1 || r.Verdict != evaly.GatePass {
		t.Fatal(report)
	}
}

func TestPolicy(t *testing.T) {
	// Arrange.
	b, c := config(t, 3), config(t, 3)
	b.ID, c.ID = "base", "dirty"
	b.Plan.Repeats, c.Plan.Repeats = 2, 2
	l := c.Lifecycle.(evaly.LifecycleFuncs[*int])
	l.CleanupFunc = func(context.Context, *int) error { return errors.New("private cleanup detail") }
	c.Lifecycle = l
	c.Graders[0] = evaly.GraderFunc[input, int, int]{
		Identity: c.Graders[0].Revision(),
		Evaluate: func(_ context.Context, v evaly.View[input, int, int]) (evaly.Grade, error) {
			return evaly.Grade{
				Status: evaly.Scored,
				Assertions: []evaly.Assertion{
					{Name: "currency", Pass: true},
					{Name: "approved", Pass: v.Case.ID != "c"},
				},
			}, nil
		},
	}
	base, candidate, err := evaly.RunPaired(t.Context(), b, c, "paired")
	if err != nil {
		t.Fatal(err)
	}
	gate := measurementPolicy()
	gate.QualityThreshold = 1
	for rule, want := range map[string]evaly.GateVerdict{"all": evaly.GateFail, "any": evaly.GatePass} {
		// Act.
		r, compareErr := evaly.Compare(
			base,
			candidate,
			evaly.AssertionObjective{ID: "pass", Revision: "1", Policy: rule},
			gate,
		)
		report := evaly.Report(r)
		healthy := r.BaselineExecution.CleanupFailures == 0 && r.CandidateExecution.CleanupFailures == 0
		admit := r.Verdict == evaly.GatePass && healthy
		// Assert.
		if compareErr != nil || r.Verdict != want || r.MatchedCases != 3 || r.CandidateAggregate.CleanupFailures != 6 ||
			admit || strings.Contains(report, "private cleanup detail") {
			t.Fatal(compareErr, report)
		}
		for _, part := range []string{"plan=all", "rule=" + rule, "cleanup=6", "direction=higher", "quality=1", "max_regression=0.1", "min_coverage=0.5", "min_matched_coverage=0.02", "min_cases=2", "bootstrap=100"} {
			if !strings.Contains(report, part) {
				t.Fatal(part, report)
			}
		}
	}
}

func checkExecutionCounts(t *testing.T, r evaly.Comparison, limit float64) {
	t.Helper()
	s := r.CandidateExecution
	blocked := 4 - int(limit)
	if s != r.BaselineExecution || s.Attempts != 4 || s.PlannedSlots != 4 || s.Dispatched != int(limit) ||
		s.Completed != int(
			limit,
		) || s.BudgetExhausted != blocked || s.Grades.Scored != int(limit)-1 || s.Grades.Errors != 1 || s.Grades.Skipped != blocked || s.PartialGrading != blocked {
		t.Fatal(s)
	}
	if len(r.Trials) != 8 {
		t.Fatal(r.Trials)
	}
	for i, side := range []string{"baseline", "candidate"} {
		rows := r.Trials[i*4 : i*4+4]
		if rows[1].CaseID != "b" || rows[1].Status != evaly.Completed || rows[1].Grades.Errors != 1 ||
			!rows[1].Dispatched {
			t.Fatal(rows)
		}
		for j, row := range rows {
			if row.Side != side || row.TrialID != r.Trials[j].TrialID || row.ExperimentID != r.Trials[j].ExperimentID {
				t.Fatal(row)
			}
			if j >= int(limit) &&
				(row.Status != evaly.BudgetExhausted || row.Dispatched || row.Grades.Skipped != 1 || row.GradingState != "partial" || row.Reason != "reservation_failure") {
				t.Fatal(row)
			}
		}
	}
}

func TestExecutionBeforeMeasurement(t *testing.T) {
	// Arrange.
	_, retry, _ := fillPair(t, -1, nil, true)
	smaller, err := evaly.Run(t.Context(), config(t, 2))
	if err != nil {
		t.Fatal(err)
	}
	o := fillObjective()
	callbacks := 0
	objective := evaly.ObjectiveFuncs{
		Descriptor: o.Identity(),
		Select: func(cs evaly.CaseIdentity) (evaly.Eligibility, error) {
			callbacks++
			return o.Eligible(cs)
		},
		Evaluate: func(r evaly.TrialRecord) (evaly.Measurement, error) { callbacks++; return o.Measure(r) },
	}
	// Act.
	r, err := evaly.Compare(smaller, retry, objective, measurementPolicy())
	// Assert.
	if err != nil || callbacks != 0 || r.Verdict != evaly.GateInvalid || len(r.Trials) != 9 ||
		r.ValidateExecution(retry) != nil {
		t.Fatal(err, callbacks, evaly.Report(r))
	}
	b, c := r.BaselineExecution, r.CandidateExecution
	if b.PlannedSlots != 2 || b.Attempts != 2 || c.PlannedSlots != 6 || c.Attempts != 7 || c.Dispatched != 6 ||
		c.SetupErrors != 1 ||
		c.Grades.Skipped != 1 ||
		r.CandidateAggregate.SetupFailures != 1 {
		t.Fatal(b, c)
	}
}

func TestExecutionFailureCountsSurviveInvalidMeasurement(t *testing.T) {
	// Arrange.
	b, c, _ := fillPair(t, 0, func(m *evaly.Metric) { m.Unit = "seconds" }, true)
	// Act.
	r, err := evaly.Compare(b, c, fillObjective(), measurementPolicy())
	// Assert.
	if err != nil || r.Verdict != evaly.GateInvalid || r.CandidateAggregate.SetupFailures != 1 ||
		r.CandidateExecution.SetupErrors != 1 ||
		r.MeasurementDiagnostic == nil {
		t.Fatal(err, r)
	}
}

func TestExecutionUsesSafeCodesAndCountsEachGrade(t *testing.T) {
	// Arrange.
	cfg := config(t, 1)
	for _, status := range []evaly.GradeStatus{evaly.NotApplicable, evaly.InsufficientEvidence} {
		cfg.Graders = append(cfg.Graders, evaly.GraderFunc[input, int, int]{
			Identity: evaly.GraderRevision{ID: string(status), Implementation: "go", Rubric: "v1"},
			Evaluate: func(context.Context, evaly.View[input, int, int]) (evaly.Grade, error) {
				return evaly.Grade{Status: status, Reasons: []string{"private response"}}, nil
			},
		})
	}
	exp, err := evaly.Run(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	record := exp.Record()
	record.Trials[0].Cleanup = evaly.CleanupStatus{State: "failed", Reason: "private cleanup"}
	record.Trials[0].Reason = "private trial"
	record.Manifest.Revision = ""
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := evaly.CanonicalJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(canonical)
	record.Manifest.Revision = hex.EncodeToString(sum[:])
	restored, err := evaly.RestoreExperiment(record)
	if err != nil {
		t.Fatal(err)
	}
	// Act.
	r, err := evaly.Compare(
		restored,
		restored,
		evaly.AssertionObjective{ID: "checks", Revision: "1", Policy: "all"},
		measurementPolicy(),
	)
	raw, marshalErr := json.Marshal(r)
	// Assert.
	if err != nil || marshalErr != nil || strings.Contains(string(raw)+evaly.Report(r), "private") ||
		r.ValidateExecution(restored) != nil {
		t.Fatal(err, marshalErr, evaly.Report(r))
	}
	want := evaly.GradeCounts{Scored: 1, NotApplicable: 1, InsufficientEvidence: 1}
	if r.CandidateExecution.Grades != want || r.BaselineExecution.Grades != want ||
		r.Trials[0].Reason != "unspecified" ||
		r.Trials[0].Cleanup.Reason != "unspecified" {
		t.Fatal(r)
	}
}

func TestExecutionRequiresDistinctTransitions(t *testing.T) {
	// Arrange.
	exp, err := evaly.Run(t.Context(), config(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	for _, manifest := range []bool{false, true} {
		record := exp.Record()
		states := &record.Trials[0].States
		if manifest {
			states = &record.Manifest.States
		}
		*states = []string{strings.Join(*states, ",")}
		record.Manifest.Revision = ""
		raw, marshalErr := json.Marshal(record)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		data, canonErr := evaly.CanonicalJSON(raw)
		if canonErr != nil {
			t.Fatal(canonErr)
		}
		sum := sha256.Sum256(data)
		record.Manifest.Revision = hex.EncodeToString(sum[:])
		// Act.
		_, restoreErr := evaly.RestoreExperiment(record)
		// Assert.
		if restoreErr == nil {
			t.Fatalf("accepted collapsed states manifest=%t", manifest)
		}
	}
}

func TestExecutionCancelledBeforeDispatchCannotScore(t *testing.T) {
	// Arrange.
	exp, err := evaly.Run(t.Context(), config(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	record := exp.Record()
	record.Manifest.State = "incomplete"
	record.Manifest.States[2] = "incomplete"
	row := &record.Trials[0]
	row.Status = evaly.Cancelled
	row.States = []string{"queued", "terminal"}
	row.Cleanup = evaly.CleanupStatus{State: "not_needed"}
	record.Manifest.Revision = ""
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	data, err := evaly.CanonicalJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	record.Manifest.Revision = hex.EncodeToString(sum[:])
	// Act.
	_, err = evaly.RestoreExperiment(record)
	// Assert.
	if err == nil {
		t.Fatal("scored without dispatch")
	}
}

func TestExecutionSharedEligibility(t *testing.T) {
	// Arrange.
	exp, err := evaly.Run(t.Context(), config(t, 4))
	if err != nil {
		t.Fatal(err)
	}
	p := measurementPolicy()
	p.MinimumMatchedCoverage = 0.5
	c, err := evaly.Compare(exp, exp, evaly.AssertionObjective{ID: "shared", Revision: "1", Policy: "all"}, p)
	if err != nil {
		t.Fatal(err)
	}
	c.BaselineAggregate.Excluded = []evaly.Exclusion{{CaseID: c.Pairs[0].CaseID, Reason: "absent"}}
	c.CandidateAggregate.Excluded = []evaly.Exclusion{{CaseID: c.Pairs[1].CaseID, Reason: "absent"}}
	for _, a := range []*evaly.Aggregate{&c.BaselineAggregate, &c.CandidateAggregate} {
		a.Eligible = 3
		a.Scored = 3
	}
	c.Pairs = c.Pairs[2:]
	c.MatchedCases = 2
	c.MatchedEligible = 3
	c.MatchedCoverage = 2.0 / 3
	c.Uncertainty.Cases = 2
	sealExecutionComparison(t, &c)
	// Act.
	err = c.ValidateExecution(exp)
	// Assert.
	if err == nil {
		t.Fatal("measured four distinct cases with three eligible")
	}
}

type changingExecutionObjective struct {
	evaly.AssertionObjective

	calls int
}

func (o *changingExecutionObjective) Identity() evaly.ObjectiveIdentity {
	o.calls++
	id := o.AssertionObjective.Identity()
	if o.calls == 7 {
		id.Revision = "changed"
	}
	return id
}

func TestExecutionLateIdentityChange(t *testing.T) {
	// Arrange.
	exp, err := evaly.Run(t.Context(), config(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	obj := new(changingExecutionObjective)
	obj.AssertionObjective = evaly.AssertionObjective{ID: "late", Revision: "1", Policy: "all"}
	// Act.
	c, err := evaly.Compare(exp, exp, obj, measurementPolicy())
	// Assert.
	if err != nil || c.Verdict != evaly.GateInvalid || c.MatchedMeansAvailable || c.Uncertainty != nil ||
		c.MatchedCases != 0 ||
		len(c.Pairs) != 0 ||
		c.CandidateAggregate.MeanAvailable ||
		c.ValidateExecution(exp) != nil {
		t.Fatal(err, obj.calls, c.Verdict, c.MatchedCases)
	}
}

func TestExecutionExclusionsUseSharedSelector(t *testing.T) {
	// Arrange.
	exp, err := evaly.Run(t.Context(), config(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	obj := evaly.AssertionObjective{ID: "test", Revision: "1", Policy: "all"}
	c, err := evaly.Compare(
		exp,
		exp,
		evaly.ObjectiveFuncs{
			Descriptor: obj.Identity(),
			Select:     func(evaly.CaseIdentity) (evaly.Eligibility, error) { return evaly.Eligibility{Reason: "excluded"}, nil },
			Evaluate:   obj.Measure,
		},
		measurementPolicy(),
	)
	if err != nil {
		t.Fatal(err)
	}
	c.CandidateAggregate.Excluded[0].Reason = "different"
	sealExecutionComparison(t, &c)
	// Act.
	err = c.ValidateExecution(exp)
	// Assert.
	if err == nil {
		t.Fatal("two decisions for one eligibility callback")
	}
}

func TestExecutionRejectsImpossibleSummary(t *testing.T) {
	for _, name := range []string{"retry", "interval", "mean"} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			b, can, _ := fillPair(t, 0, nil, true)
			c, err := evaly.Compare(can, b, fillObjective(), measurementPolicy())
			if err != nil || c.ValidateExperiments(can, b) != nil {
				t.Fatal(err)
			}
			switch name {
			case "retry":
				for i := range c.Trials {
					row := &c.Trials[i]
					if row.Status == evaly.SetupError {
						row.Cleanup.State = "failed"
						row.Cleanup.Reason = "cleanup_failure"
						c.BaselineExecution.CleanupFailures++
						c.BaselineAggregate.CleanupFailures++
						break
					}
				}
			case "interval":
				c.Uncertainty.Lower = 51
				c.Uncertainty.Upper = 51
			case "mean":
				c.CandidateAggregate.Mean = 0
			}
			sealExecutionComparison(t, &c)
			// Act.
			err = c.ValidateExecution(b)
			// Assert.
			if err == nil {
				t.Fatal("accepted inconsistent execution summary")
			}
		})
	}
}

func sealExecutionComparison(t *testing.T, c *evaly.Comparison) {
	t.Helper()
	c.Revision = ""
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	data, err := evaly.CanonicalJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	c.Revision = hex.EncodeToString(sum[:])
}

type transientExecutionObjective struct {
	evaly.AssertionObjective

	calls    int
	measured int
}

func (o *transientExecutionObjective) Identity() evaly.ObjectiveIdentity {
	o.calls++
	id := o.AssertionObjective.Identity()
	if o.calls == 5 || o.calls == 6 {
		id.Revision = "temporary"
		id.Maximum = 10
	}
	return id
}

func (o *transientExecutionObjective) Measure(t evaly.TrialRecord) (evaly.Measurement, error) {
	o.measured++
	m, err := o.AssertionObjective.Measure(t)
	if o.measured == 2 {
		m.Value = 8
	}
	return m, err
}

func TestExecutionTransientIdentity(t *testing.T) {
	// Arrange.
	exp, err := evaly.Run(t.Context(), config(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	obj := new(transientExecutionObjective)
	obj.AssertionObjective = evaly.AssertionObjective{ID: "scope", Revision: "1", Policy: "all"}
	policy := measurementPolicy()
	policy.MinimumMatchedCases = 1
	// Act.
	c, err := evaly.Compare(exp, exp, obj, policy)
	// Assert.
	if err != nil || c.Verdict != evaly.GateInvalid || obj.measured != 1 || c.MatchedMeansAvailable ||
		c.ValidateExecution(exp) != nil {
		t.Fatal(err, c.Verdict, c.MatchedCandidateMean, obj.measured)
	}
}

func TestExecutionPairScheduleAndInterval(t *testing.T) {
	for _, name := range []string{"third", "interval"} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			left, right := config(t, 1), config(t, 1)
			left.ID, right.ID = "left", "right"
			b, v, err := evaly.RunPaired(t.Context(), left, right, "pair")
			if err != nil {
				t.Fatal(err)
			}
			c, err := evaly.Compare(
				b,
				v,
				evaly.AssertionObjective{ID: "pairs", Revision: "1", Policy: "all"},
				measurementPolicy(),
			)
			if err != nil {
				t.Fatal(err)
			}
			if name == "third" {
				c.Trials[0].ExperimentID = "third"
				c.Trials[0].TrialID = "third/" + c.Trials[0].CaseID + "/0/0"
			} else {
				c.Uncertainty.Limitation = "arbitrary"
			}
			sealExecutionComparison(t, &c)
			// Act.
			err = c.ValidateExecution(v)
			// Assert.
			if err == nil {
				t.Fatal("accepted changed schedule or interval")
			}
		})
	}
}

func TestExecutionSelectorLimit(t *testing.T) {
	// Arrange.
	cfg := config(t, 2)
	cfg.Target = evaly.TargetFunc[input, int, *int](
		func(context.Context, input, evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
			return evaly.TargetResult[int]{Usage: evaly.Usage{Known: true}}, evaly.ErrInvalid
		},
	)
	exp, err := evaly.Run(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	obj := evaly.AssertionObjective{ID: "selector", Revision: "1", Policy: "all"}
	c, err := evaly.Compare(
		exp,
		exp,
		evaly.ObjectiveFuncs{
			Descriptor: obj.Identity(),
			Select: func(cs evaly.CaseIdentity) (evaly.Eligibility, error) {
				if cs.ID == "a" {
					return evaly.Eligibility{Reason: "excluded"}, nil
				}
				return evaly.Eligibility{Eligible: true}, nil
			},
			Evaluate: obj.Measure,
		},
		measurementPolicy(),
	)
	if err != nil || c.ValidateExecution(exp) != nil || c.MatchedEligible != 1 {
		t.Fatal(err)
	}
	for _, a := range []*evaly.Aggregate{&c.BaselineAggregate, &c.CandidateAggregate} {
		a.Excluded[1].Reason = "setup_error"
	}
	sealExecutionComparison(t, &c)
	// Act.
	err = c.ValidateExecution(exp)
	// Assert.
	if err == nil {
		t.Fatal("two selector exclusions for one ineligible case")
	}
}

func TestExecutionSingleBaselinePlan(t *testing.T) {
	// Arrange.
	b, err := evaly.Run(t.Context(), config(t, 2))
	if err != nil {
		t.Fatal(err)
	}
	x, err := evaly.Run(t.Context(), config(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	obj := evaly.AssertionObjective{ID: "test", Revision: "1", Policy: "all"}
	c, err := evaly.Compare(b, x, obj, measurementPolicy())
	if err != nil || c.ValidateExecution(x) != nil || c.BaselineExecution.Grades.Scored != 2 {
		t.Fatal(err, c.BaselineExecution)
	}
	for i := range 2 {
		row := &c.Trials[i]
		row.GradingState = "partial"
		row.UsageError = "reconciliation_failure"
		row.GradingStopReason = row.UsageError
	}
	c.Trials[0].Grades = evaly.GradeCounts{Skipped: 1}
	c.BaselineExecution.Grades = evaly.GradeCounts{Scored: 1, Skipped: 1}
	c.BaselineExecution.PartialGrading = 2
	c.BaselineExecution.UsageErrors = 2
	sealExecutionComparison(t, &c)
	// Act.
	err = c.ValidateExecution(x)
	// Assert.
	if err == nil {
		t.Fatal("inconsistent stop policy across baseline trials")
	}
}
func TestExecutionRejectsMixedPair(t *testing.T) {
	// Arrange.
	a, b := config(t, 1), config(t, 1)
	a.ID, b.ID = "base", "next"
	a.Plan.Concurrency, a.Plan.StopOnInfrastructure = 1, true
	b.Plan = a.Plan
	clean, _, err := evaly.RunPaired(t.Context(), a, b, "same")
	if err != nil {
		t.Fatal(err)
	}
	life := b.Lifecycle.(evaly.LifecycleFuncs[*int])
	life.CleanupFunc = func(context.Context, *int) error { return evaly.ErrInvalid }
	b.Lifecycle = life
	skipped, dirty, err := evaly.RunPaired(t.Context(), a, b, "same")
	if err != nil || skipped.Record().Trials[0].Status != evaly.InfrastructureStop {
		t.Fatal(err)
	}
	p := measurementPolicy()
	p.MinimumMatchedCases = 1
	original := evaly.AssertionObjective{ID: "test", Revision: "v1", Policy: "all"}
	calls := 0
	o := evaly.ObjectiveFuncs{
		Descriptor: original.Identity(),
		Select:     func(id evaly.CaseIdentity) (evaly.Eligibility, error) { calls++; return original.Eligible(id) },
		Evaluate:   func(r evaly.TrialRecord) (evaly.Measurement, error) { calls++; return original.Measure(r) },
	}
	// Act.
	c, err := evaly.Compare(clean, dirty, o, p)
	report := evaly.Report(c)
	// Assert.
	if !errors.Is(err, evaly.ErrConflict) || calls != 0 || c.CandidateExecution.CleanupFailures != 1 ||
		c.Revision != "" {
		t.Fatalf("verdict=%s calls=%d validate=%v", c.Verdict, calls, c.ValidateExperiments(clean, dirty))
	}
	if strings.Contains(report, "scored 0/0") || strings.Contains(report, "matched 0/0") ||
		!strings.HasPrefix(report, "evaly unavailable") || !strings.Contains(report, "objective unavailable") ||
		!strings.Contains(report, "comparison unavailable") || !strings.Contains(report, "cleanup=1") {
		t.Fatal(report)
	}
}

func TestExecutionRejectsUnexplainedPair(t *testing.T) {
	// Arrange.
	a, b := config(t, 1), config(t, 1)
	a.ID, b.ID = "base", "next"
	a.Plan.Concurrency, a.Plan.StopOnInfrastructure = 1, true
	b.Plan = a.Plan
	_, clean, err := evaly.RunPaired(t.Context(), a, b, "same")
	if err != nil {
		t.Fatal(err)
	}
	life := b.Lifecycle.(evaly.LifecycleFuncs[*int])
	life.CleanupFunc = func(context.Context, *int) error { return evaly.ErrInvalid }
	b.Lifecycle = life
	skipped, dirty, err := evaly.RunPaired(t.Context(), a, b, "same")
	if err != nil || skipped.Record().Trials[0].Status != evaly.InfrastructureStop {
		t.Fatal(err)
	}
	p := measurementPolicy()
	p.MinimumMatchedCases = 1
	o := evaly.AssertionObjective{ID: "test", Revision: "v1", Policy: "all"}
	valid, err := evaly.Compare(dirty, skipped, o, p)
	if err != nil || valid.ValidateExperiments(dirty, skipped) != nil {
		t.Fatal("control", err)
	}
	// Act.
	c, err := evaly.Compare(clean, skipped, o, p)
	// Assert.
	if !errors.Is(err, evaly.ErrConflict) {
		t.Fatalf("expected joint schedule conflict, got %v", err)
	}
	valid.Baseline, valid.BaselineExecution, valid.BaselineAggregate = c.Baseline, c.BaselineExecution, c.BaselineAggregate
	valid.Trials = c.Trials
	sealExecutionComparison(t, &valid)
	if valid.ValidateExecution(skipped) != nil || valid.ValidateExperiments(clean, skipped) == nil {
		t.Fatalf(
			"unexplained stop accepted, verdict=%s, baseline status=%s cleanup=%s, candidate status=%s",
			c.Verdict,
			c.Trials[0].Status,
			c.Trials[0].Cleanup.State,
			c.Trials[1].Status,
		)
	}
}
func TestExecutionSamePairedParticipant(t *testing.T) {
	// Arrange.
	run := func(bad int) evaly.Experiment {
		a, b := config(t, 3), config(t, 3)
		a.ID, b.ID = "A", "B"
		a.Plan.StopOnInfrastructure = true
		b.Plan = a.Plan
		old := a.Target
		a.Target = evaly.TargetFunc[input, int, *int](
			func(ctx context.Context, i input, tc evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
				*tc.Environment = i.Numbers[0]
				return old.Run(ctx, i, tc)
			},
		)
		life := a.Lifecycle.(evaly.LifecycleFuncs[*int])
		end := make(chan struct{})
		life.CleanupFunc = func(ctx context.Context, i *int) error {
			if *i == 2 {
				close(end)
			}
			if *i == bad {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-end:
					return evaly.ErrInvalid
				}
			}
			return nil
		}
		a.Lifecycle = life
		x, _, err := evaly.RunPaired(t.Context(), a, b, "paired")
		if err != nil || x.Record().Manifest.State != "sealed" {
			t.Fatal(err, x.Record().Manifest.State)
		}
		return x
	}
	x, y := run(0), run(1)
	// Act.
	c, err := evaly.Compare(
		x,
		y,
		evaly.AssertionObjective{ID: "assert", Revision: "1", Policy: "all"},
		measurementPolicy(),
	)
	validated := c.ValidateExperiments(x, y)
	// Assert.
	if err != nil || validated != nil {
		t.Fatalf(
			"Compare=%v verdict=%s ValidateExecution=%v ValidateExperiments=%v",
			err,
			c.Verdict,
			c.ValidateExecution(y),
			validated,
		)
	}
}
