package optimizer_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/internal/fixtures"
	"github.com/skosovsky/evaly/optimizer"
)

type recipe struct {
	Offset int `json:"offset"`
}

func splitDataset(t testing.TB, id string) evaly.Dataset[fixtures.Calculation, int] {
	t.Helper()
	left := map[string]int{"train": 1, "calibration": 3, "holdout": 5}[id]
	ref := left + 2
	d, e := (evaly.DatasetDraft[fixtures.Calculation, int]{Selection: "all", Cases: []evaly.Case[fixtures.Calculation, int]{{ID: id, Input: fixtures.Calculation{Left: left, Right: 2}, Reference: &ref}}}).Seal(
		fixtures.InputCodec(),
		fixtures.ReferenceCodec(),
	)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func searchConfig(t testing.TB, budget float64) optimizer.Config[recipe, fixtures.Calculation, int] {
	t.Helper()
	training, calibration, holdout := splitDataset(
		t,
		"train",
	), splitDataset(
		t,
		"calibration",
	), splitDataset(
		t,
		"holdout",
	)
	base, e := fixtures.CalculationConfig("calibration-baseline", "good", "")
	if e != nil {
		t.Fatal(e)
	}
	base.Dataset = calibration
	calBase, e := evaly.Run(context.Background(), base)
	if e != nil {
		t.Fatal(e)
	}
	base.ID = "holdout-baseline"
	base.Dataset = holdout
	holdBase, e := evaly.Run(context.Background(), base)
	if e != nil {
		t.Fatal(e)
	}
	codec := evaly.JSONCodec[recipe]{ID: "recipe", Version: "1"}
	first, e := optimizer.Seal("first", "", "enumeration-v1", recipe{}, codec)
	if e != nil {
		t.Fatal(e)
	}
	second, e := optimizer.Seal("second", "", "enumeration-v1", recipe{Offset: 1}, codec)
	if e != nil {
		t.Fatal(e)
	}
	b, e := evaly.NewMemoryBudget(budget)
	if e != nil {
		t.Fatal(e)
	}
	return optimizer.Config[recipe, fixtures.Calculation, int]{
		ID:                "search",
		Algorithm:         "enumeration-v1",
		StopRevision:      "bounded-v1",
		MaximumCandidates: 2,
		Timeout:           time.Second,
		Split: optimizer.Split[fixtures.Calculation, int]{
			Revision:    "split-v1",
			Training:    training,
			Calibration: calibration,
			Holdout:     holdout,
		},
		MaximumRounds: 1,
		Proposal: optimizer.NewStaticProposer[recipe, fixtures.Calculation, int](
			"static-v1",
			[]optimizer.Candidate[recipe]{first, second},
		),
		Constraints: optimizer.ConstraintsFunc[recipe]{
			Identity: "nonnegative-v1",
			Assess: func(_ context.Context, value recipe, _ optimizer.EvaluationSummary) (optimizer.Feasibility, error) {
				return optimizer.Feasibility{Feasible: value.Offset >= 0, Reason: "nonnegative"}, nil
			},
		},
		Evaluate: func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
			candidate, dataset, budget := req.Candidate, req.Dataset, req.Budget
			r, e := candidate.Value()
			if e != nil {
				return evaly.Experiment{}, e
			}
			c, e := fixtures.CalculationConfig(req.ExperimentID, "good", "")
			if e != nil {
				return evaly.Experiment{}, e
			}
			c.Dataset = dataset
			c.Budget = budget
			original := c.Target
			c.Target = evaly.TargetFunc[fixtures.Calculation, fixtures.CalculationOutput, *fixtures.Environment](
				func(ctx context.Context, i fixtures.Calculation, tc evaly.TrialContext[*fixtures.Environment]) (evaly.TargetResult[fixtures.CalculationOutput], error) {
					o, e := original.Run(ctx, i, tc)
					o.Output.Sum += r.Offset
					return o, e
				},
			)
			return evaly.Run(ctx, c)
		},
		Budget:              b,
		Ledger:              &optimizer.MemoryLedger{},
		CalibrationBaseline: calBase,
		HoldoutBaseline:     holdBase,
		Gate:                fixtures.Gate(),
		Objective:           fixtures.Objective(),
		Codec:               codec,
	}
}
func TestBoundedSearchIncompleteCannotWin(t *testing.T) {
	// Arrange.
	c := searchConfig(t, 1)
	// Act.
	result, e := optimizer.Search(context.Background(), c)
	// Assert.
	if e != nil {
		t.Fatal(e)
	}
	if len(result.History) != 2 || result.History[0].State != "evaluated" || result.History[1].State != "incomplete" ||
		result.Winner == result.History[1].Candidate.Revision ||
		result.History[1].Experiment == nil ||
		len(result.History[1].Experiment.Trials) != 1 {
		t.Fatal(result)
	}
}
func TestProposalIsolationInvalidCandidatesAndContamination(t *testing.T) {
	// Arrange.
	c := searchConfig(t, 20)
	c.Proposal = optimizer.ProposalFunc[recipe, fixtures.Calculation, int]{
		Identity: "scripted-proposal-v1",
		Generate: func(_ context.Context, r optimizer.ProposalRequest[fixtures.Calculation, int]) (optimizer.ProposalResult[recipe], error) {
			training, e := r.Training.Cases()
			if e != nil {
				t.Fatal(e)
			}
			calibration, e := r.Calibration.Cases()
			if e != nil {
				t.Fatal(e)
			}
			if training[0].ID == "holdout" || calibration[0].ID == "holdout" {
				t.Fatal("holdout leaked")
			}
			return optimizer.ProposalResult[recipe]{
				Candidates: []optimizer.Proposal[recipe]{
					{ID: "valid", Value: recipe{}},
					{ID: "invalid", Value: recipe{Offset: -1}},
				},
				Usage: evaly.Usage{Known: true}, Exhausted: true,
			}, nil
		},
	}
	// Act.
	first, e := optimizer.Search(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	c.ID = "search-two"
	second, e := optimizer.Search(context.Background(), c)
	// Assert.
	if e != nil || first.Contaminated || !second.Contaminated || first.History[1].Feasible ||
		first.Winner == "" ||
		first.HoldoutComparison == nil {
		t.Fatal(e, first, second)
	}
	c.Split.Holdout = c.Split.Calibration
	if _, e = optimizer.Search(context.Background(), c); !errors.Is(e, evaly.ErrConflict) {
		t.Fatal("overlapping split accepted", e)
	}
}

func TestSearchUsesDeclaredDirectionAndAbsentMeasurements(t *testing.T) {
	// Arrange: the host deliberately selects lower-is-better values, independent of assertion quality.
	c := searchConfig(t, 20)
	identity := fixtures.Objective().Identity()
	identity.ID = "host-error-cost"
	identity.Unit = "cost"
	identity.Direction = "lower"
	c.Objective = evaly.ObjectiveFuncs{Descriptor: identity,
		Select: func(evaly.CaseIdentity) (evaly.Eligibility, error) { return evaly.Eligibility{Eligible: true}, nil },
		Evaluate: func(trial evaly.TrialRecord) (evaly.Measurement, error) {
			pass, available := evaly.AssertionOutcome(trial.Grades, "all")
			if !available {
				return evaly.Measurement{Reason: "missing_cost"}, nil
			}
			value := 0.0
			if pass {
				value = 1
			}
			return evaly.Measurement{Present: true, Value: value}, nil
		}}
	c.Gate.QualityThreshold = 1
	c.Gate.MaximumRegression = 1
	// Act.
	result, err := optimizer.Search(context.Background(), c)
	// Assert.
	if err != nil || result.Winner != result.History[1].Candidate.Revision || len(result.Ranking) != 2 ||
		result.History[1].Quality == nil ||
		*result.History[1].Quality != 0 ||
		result.Objective != identity {
		t.Fatal(result, err)
	}

	// Arrange: all measurements are unavailable, never a zero-ranked candidate.
	c.ID = "missing-search"
	missing := c.Objective.(evaly.ObjectiveFuncs)
	missing.Evaluate = func(evaly.TrialRecord) (evaly.Measurement, error) {
		return evaly.Measurement{Reason: "missing_cost"}, nil
	}
	c.Objective = missing
	// Act.
	result, err = optimizer.Search(context.Background(), c)
	// Assert.
	if err != nil || result.Winner != "" || len(result.Ranking) != 0 {
		t.Fatal(result, err)
	}
	for _, entry := range result.History {
		if entry.Quality != nil || entry.State != "incomplete" {
			t.Fatal(entry)
		}
	}
}

func TestInvalidObjectivePreventsPaidDispatch(t *testing.T) {
	// Arrange.
	for _, objective := range []evaly.Objective{nil, evaly.AssertionObjective{ID: "broken", Revision: "1", Policy: "unknown"}} {
		c := searchConfig(t, 20)
		c.Objective = objective
		calls := 0
		c.Proposal = optimizer.ProposalFunc[recipe, fixtures.Calculation, int]{
			Identity: "paid",
			Generate: func(context.Context, optimizer.ProposalRequest[fixtures.Calculation, int]) (optimizer.ProposalResult[recipe], error) {
				calls++
				return optimizer.ProposalResult[recipe]{}, nil
			},
		}
		c.Evaluate = func(context.Context, optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
			calls++
			return evaly.Experiment{}, nil
		}
		// Act.
		_, err := optimizer.Search(context.Background(), c)
		// Assert.
		if !errors.Is(err, evaly.ErrInvalid) || calls != 0 {
			t.Fatal(err, calls)
		}
	}
}

func TestExecutionSearchObjectiveChanges(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	objective := fixtures.Objective()
	cfg.Objective = &objective
	evaluate := cfg.Evaluate
	calls := 0
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		calls++
		objective.Revision = "changed"
		return evaluate(ctx, req)
	}
	// Act.
	result, err := optimizer.Search(t.Context(), cfg)
	// Assert.
	if err != nil || calls != 1 || result.Winner != "" || result.Holdout != nil || len(result.Ranking) != 0 ||
		result.State != "stopped" ||
		result.History[0].Quality != nil {
		t.Fatal(err, calls, result.Winner, result.State, len(result.Ranking))
	}
}

type deniedGradeBudget struct{ evaly.Budget }

func (b deniedGradeBudget) Reserve(ctx context.Context, id string, units float64) (evaly.Reservation, error) {
	if strings.HasSuffix(id, "/grader/sum") {
		return evaly.Reservation{}, evaly.ErrBudget
	}
	return b.Budget.Reserve(ctx, id, units)
}

func TestExecutionSearchGradingBudget(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	cfg.Budget = deniedGradeBudget{cfg.Budget}
	// Act.
	r, err := optimizer.Search(t.Context(), cfg)
	// Assert.
	if err != nil || len(r.History) != 1 || r.State != "stopped" || r.Reason != "evaluation_budget" || r.Winner != "" ||
		r.Holdout != nil {
		t.Fatal(err, r.State, r.Reason, len(r.History))
	}
}

func TestExecutionSearchExcludedAttempt(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	evaluate := cfg.Evaluate
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		if req.Phase != "holdout" {
			return evaluate(ctx, req)
		}
		c, err := fixtures.CalculationConfig(req.ExperimentID, "good", "")
		if err != nil {
			return evaly.Experiment{}, err
		}
		c.Dataset, c.Budget = req.Dataset, req.Budget
		c.Target = evaly.TargetFunc[fixtures.Calculation, fixtures.CalculationOutput, *fixtures.Environment](
			func(context.Context, fixtures.Calculation, evaly.TrialContext[*fixtures.Environment]) (evaly.TargetResult[fixtures.CalculationOutput], error) {
				return evaly.TargetResult[fixtures.CalculationOutput]{}, evaly.ErrInvalid
			},
		)
		return evaly.Run(ctx, c)
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil || r.HoldoutComparison.CandidateAggregate.Excluded[0].Reason != "target_error" {
		t.Fatal(err)
	}
	r.HoldoutComparison.CandidateAggregate.Excluded[0].Reason = "setup_error"
	resealComparison(t, r.HoldoutComparison)
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("wrong exclusion reason")
	}
}

type transientSearchObjective struct {
	evaly.AssertionObjective

	active bool
	change bool
}

func (o *transientSearchObjective) Measure(t evaly.TrialRecord) (evaly.Measurement, error) {
	o.change = o.active
	return o.AssertionObjective.Measure(t)
}
func (o *transientSearchObjective) Identity() evaly.ObjectiveIdentity {
	id := o.AssertionObjective.Identity()
	if o.change {
		id.Revision = "changed"
		o.change = false
	}
	return id
}

func TestExecutionSearchTransient(t *testing.T) {
	for _, when := range []int{1, 2, 3} {
		// Arrange.
		cfg := searchConfig(t, 30)
		obj := new(transientSearchObjective)
		obj.AssertionObjective = fixtures.Objective()
		cfg.Objective = obj
		evaluate := cfg.Evaluate
		calls := 0
		cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
			calls++
			obj.active = calls == when
			return evaluate(ctx, req)
		}
		// Act.
		r, err := optimizer.Search(t.Context(), cfg)
		// Assert.
		if err != nil || calls != when || r.State != "stopped" || r.HoldoutComparison != nil ||
			(when < 3 && r.Winner != "") {
			t.Errorf("when=%d calls=%d state=%s err=%v", when, calls, r.State, err)
		}
	}
}

func TestExecutionSearchStoppedBudgetRestore(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	cfg.Budget = deniedGradeBudget{cfg.Budget}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.States = []string{"proposing", "selecting", "completed"}
	r.State = "completed"
	r.Reason = "no_selectable_candidate"
	round := &r.RoundHistory[0]
	round.State = "completed"
	round.Reason = ""
	round.ReceivedCount = 1
	round.Received = round.Received[:1]
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("completed after grader budget stop")
	}
}

func TestExecutionSearchChangedConstraints(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	objective := fixtures.Objective()
	cfg.Objective = &objective
	cfg.Constraints = optimizer.ConstraintsFunc[recipe]{
		Identity: "revision",
		Assess: func(context.Context, recipe, optimizer.EvaluationSummary) (optimizer.Feasibility, error) {
			objective.Revision = "changed"
			return optimizer.Feasibility{Feasible: true}, nil
		},
	}
	// Act.
	r, err := optimizer.Search(t.Context(), cfg)
	// Assert.
	if err != nil || r.State != "stopped" || len(r.History) != 1 || r.History[0].Quality != nil ||
		r.History[0].Comparison != nil ||
		r.BestMeasured != "" ||
		len(r.Ranking) != 0 ||
		r.Winner != "" {
		t.Fatal(err, r.State, r.BestMeasured)
	}
}

func TestExecutionSearchFailedComparisonRestore(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	obj := new(transientSearchObjective)
	obj.AssertionObjective = fixtures.Objective()
	cfg.Objective = obj
	evaluate := cfg.Evaluate
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		obj.active = true
		return evaluate(ctx, req)
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil || r.State != "stopped" {
		t.Fatal(err)
	}
	r.States = []string{"proposing", "selecting", "completed"}
	r.State = "completed"
	r.Reason = "no_selectable_candidate"
	round := &r.RoundHistory[0]
	round.State = "completed"
	round.Reason = ""
	round.ReceivedCount = 1
	round.Received = round.Received[:1]
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("completed after failed comparison")
	}
}

type deniedTargetBudget struct{ evaly.Budget }

func (b deniedTargetBudget) Reserve(ctx context.Context, id string, units float64) (evaly.Reservation, error) {
	if strings.HasSuffix(id, "/target") {
		<-ctx.Done()
		return evaly.Reservation{}, evaly.ErrBudget
	}
	return b.Budget.Reserve(ctx, id, units)
}

func TestExecutionSearchCancelledReservation(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	cfg.Timeout = 5 * time.Second
	cfg.Budget = deniedTargetBudget{cfg.Budget}
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		c, err := fixtures.CalculationConfig(req.ExperimentID, "good", "")
		if err != nil {
			return evaly.Experiment{}, err
		}
		c.Dataset, c.Budget = req.Dataset, req.Budget
		c.Plan.Timeout = 20 * time.Millisecond
		return evaly.Run(ctx, c)
	}
	// Act.
	r, err := optimizer.Search(t.Context(), cfg)
	// Assert.
	if err != nil || len(r.History) != 1 || r.Reason != "evaluation_budget" ||
		r.History[0].Experiment.Trials[0].Reason != "reservation_failure" {
		t.Fatal(err, len(r.History), r.State, r.Reason)
	}
}

func TestExecutionSearchIncompleteBaseline(t *testing.T) {
	for _, phase := range []string{"calibration", "holdout"} {
		t.Run(phase, func(t *testing.T) {
			// Arrange.
			cfg := searchConfig(t, 30)
			evaluate := cfg.Evaluate
			cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
				if req.Phase != phase {
					return evaluate(ctx, req)
				}
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				exp, _ := evaluate(cancelled, req)
				return exp, evaly.ErrBudget
			}
			r, err := optimizer.Search(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			if phase == "calibration" {
				r.Provenance.CalibrationBaseline = r.History[0].Experiment.Manifest.Revision
			} else {
				r.Provenance.HoldoutBaseline = r.Holdout.Manifest.Revision
			}
			r = resealSearch(t, r)
			// Act.
			_, err = optimizer.RestoreResult(r, cfg.Codec)
			// Assert.
			if err == nil {
				t.Fatal("incomplete baseline")
			}
		})
	}
}

func TestExecutionSearchLocalBaselinePlan(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	cfg.Gate.QualityThreshold = 0
	cfg.Gate.MaximumRegression = 1
	evaluate := cfg.Evaluate
	first := true
	var baseline evaly.Experiment
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		if !first {
			return evaluate(ctx, req)
		}
		first = false
		c, err := fixtures.CalculationConfig(req.ExperimentID, "good", "")
		if err != nil {
			return evaly.Experiment{}, err
		}
		c.Dataset, c.Budget = req.Dataset, req.Budget
		c.Plan.Timeout++
		baseline, err = evaly.Run(ctx, c)
		if err != nil {
			return evaly.Experiment{}, err
		}
		return baseline, context.Canceled
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := evaly.RestoreExperiment(*r.History[1].Experiment)
	if err != nil {
		t.Fatal(err)
	}
	truth, err := evaly.Compare(baseline, candidate, cfg.Objective, cfg.Gate)
	c := r.History[1].Comparison
	if err != nil || truth.Verdict != evaly.GateInvalid || c.Verdict != evaly.GatePass {
		t.Fatal(err)
	}
	c.Baseline, c.Trials, c.BaselineExecution = truth.Baseline, truth.Trials, truth.BaselineExecution
	r.Provenance.CalibrationBaseline = c.Baseline
	resealComparison(t, c)
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("pass across incompatible local plans")
	}
}
func TestExecutionSearchInconsistentCancellation(t *testing.T) {
	// Arrange
	cfg := searchConfig(t, 30)
	evaluate := cfg.Evaluate
	calls := 0
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		calls++
		if calls > 1 {
			return evaluate(ctx, req)
		}
		c, err := fixtures.CalculationConfig(req.ExperimentID, "good", "")
		if err != nil {
			t.Fatal(err)
		}
		c.Dataset = req.Dataset
		c.Budget = deniedTargetBudget{req.Budget}
		c.Plan.Timeout = 50 * time.Millisecond
		exp, err := evaly.Run(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		e := exp.Record()
		x := &e.Trials[0]
		if x.Reason != "reservation_failure" || x.GradingStopReason != x.Reason || x.Status != evaly.Cancelled {
			t.Fatal(x)
		}
		x.Reason = "cancelled_before_dispatch"
		resealEvaluation(t, &optimizer.Evaluation{Experiment: &e, Comparison: &evaly.Comparison{}})
		return evaly.RestoreExperiment(e)
	}
	// Act
	r, err := optimizer.Search(t.Context(), cfg)
	// Assert
	if calls != 1 {
		t.Fatalf("calls=%d state=%s reason=%s err=%v", calls, r.State, r.Reason, err)
	}
}
func TestRestoreGradingPlan(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		rc, err := fixtures.CalculationConfig(req.ExperimentID, "judge-error", "")
		if err != nil {
			return evaly.Experiment{}, err
		}
		rc.Dataset, rc.Budget = req.Dataset, req.Budget
		g := rc.Graders[0].(evaly.GraderFunc[fixtures.Calculation, fixtures.CalculationOutput, int])
		g.Identity.ID = "second"
		rc.Graders = append(rc.Graders, g)
		return evaly.Run(ctx, rc)
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = optimizer.RestoreResult(r, cfg.Codec); err != nil {
		t.Fatal("original", err)
	}
	e := &r.History[0]
	if len(e.Experiment.Trials[0].Grades) != 2 || e.Comparison.CandidateExecution.Grades.Errors != 2 {
		t.Fatal("expected two grader errors")
	}
	e.Experiment.Manifest.Plan.StopOnInfrastructure = true
	resealEvaluation(t, e)
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("accepted further grading after the first grader error")
	}
}
func TestRestoreCriticalEvidenceLoss(t *testing.T) {
	// Arrange
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	base, err := fixtures.CalculationConfig("holdout-baseline", "good", "")
	if err != nil {
		t.Fatal(err)
	}
	e := r.Holdout
	e.Manifest.CriticalEvidence = true
	capture, err := evaly.NewCapture(base.Capture)
	if err != nil {
		t.Fatal(err)
	}
	capture.MarkIncomplete()
	e.Trials[0].Evidence = capture.Seal()
	resealEvaluation(t, &optimizer.Evaluation{Experiment: e, Comparison: r.HoldoutComparison})
	// Act
	_, err = evaly.RestoreExperiment(*e)
	// Assert.
	if err == nil {
		t.Fatal("accepted complete grading after critical evidence loss")
	}
}
func TestRestoreSerialStop(t *testing.T) {
	// Arrange
	cfg := searchConfig(t, 30)
	base, err := fixtures.CalculationConfig("holdout-baseline", "good", "")
	if err != nil {
		t.Fatal(err)
	}
	base.Dataset = cfg.Split.Holdout
	base.Plan.Repeats, base.Plan.Concurrency, base.Plan.StopOnInfrastructure = 2, 1, true
	cfg.HoldoutBaseline, err = evaly.Run(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	original := cfg.Evaluate
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		if req.Phase != "holdout" {
			return original(ctx, req)
		}
		c := base
		c.Budget = req.Budget
		c.ID = req.ExperimentID
		return evaly.Run(ctx, c)
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = optimizer.RestoreResult(r, cfg.Codec); err != nil {
		t.Fatal("control", err)
	}
	c, e := r.HoldoutComparison, r.Holdout
	if len(e.Trials) != 2 || c.Verdict != evaly.GatePass {
		t.Fatal("fixture")
	}
	e.Trials[0].Cleanup = evaly.CleanupStatus{State: "failed", Reason: "cleanup_failure"}
	c.Trials[c.BaselineExecution.Attempts].Cleanup = evaly.CleanupSummary(e.Trials[0].Cleanup)
	c.CandidateExecution.CleanupFailures++
	c.CandidateAggregate.CleanupFailures++
	resealEvaluation(t, &optimizer.Evaluation{Experiment: e, Comparison: c})
	r = resealSearch(t, r)
	// Act
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert
	if err == nil {
		t.Fatalf(
			"accepted verdict=%s, concurrency=%d stop=%v, cleanup0=%s, status1=%s",
			c.Verdict,
			e.Manifest.Plan.Concurrency,
			e.Manifest.Plan.StopOnInfrastructure,
			e.Trials[0].Cleanup.State,
			e.Trials[1].Status,
		)
	}
}
func TestRestoreEvidenceAcrossSearch(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	base, err := fixtures.CalculationConfig("calibration-baseline", "good", "")
	if err != nil {
		t.Fatal(err)
	}
	capture, err := evaly.NewCapture(base.Capture)
	if err != nil {
		t.Fatal(err)
	}
	capture.MarkIncomplete()
	loss := capture.Seal()
	e := &r.History[0]
	e.Experiment.Trials[0].Evidence = loss
	e.Comparison.Trials[e.Comparison.BaselineExecution.Attempts].EvidenceRevision = loss.Revision
	resealEvaluation(t, e)
	c := r.HoldoutComparison
	r.Holdout.Manifest.CriticalEvidence = true
	resealEvaluation(t, &optimizer.Evaluation{Experiment: r.Holdout, Comparison: c})
	if _, err = optimizer.RestoreResult(resealSearch(t, r), cfg.Codec); err != nil {
		t.Fatal("control", err)
	}
	c.Trials[0].EvidenceRevision = loss.Revision
	resealComparison(t, c)
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatalf(
			"accepted known %s evidence for holdout baseline critical=%v scored=%d verdict=%s",
			loss.State,
			r.Holdout.Manifest.CriticalEvidence,
			c.Trials[0].Grades.Scored,
			c.Verdict,
		)
	}
}
func TestRestorePlaceholderOrder(t *testing.T) {
	// Arrange
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	c, e := r.HoldoutComparison, r.Holdout
	e.Manifest.Plan.StopOnInfrastructure = true
	e.Manifest.Plan.Concurrency = 1
	e.Manifest.Plan.Repeats = 2
	e.Manifest.State = "incomplete"
	e.Manifest.States[2] = "incomplete"
	e.Trials = append(e.Trials, e.Trials[0])
	c.Trials = append(c.Trials, c.Trials[1])
	second := &e.Trials[1]
	second.Repeat++
	second.Seed++
	second.ID = e.Manifest.ID + "/" + second.CaseID + "/1/0"
	c.Trials[2].Repeat++
	c.Trials[2].Seed++
	c.Trials[2].TrialID = second.ID
	x := &e.Trials[0]
	x.States = []string{"queued", "terminal"}
	x.TargetUsage = evaly.Usage{}
	x.Cleanup = evaly.CleanupStatus{State: "not_needed"}
	x.Status = evaly.InfrastructureStop
	x.Reason = string(x.Status)
	x.GradingState = "partial"
	x.GradingStopReason = x.Reason
	x.SkippedGraders = []evaly.SkippedGrader{{Revision: x.Grades[0].Revision, Reason: x.Reason}}
	x.Grades = nil
	row := &c.Trials[1]
	row.Cleanup = evaly.CleanupSummary(x.Cleanup)
	row.Started = false
	row.Dispatched = false
	row.Status = x.Status
	row.Reason = x.Reason
	row.GradingState = x.GradingState
	row.GradingStopReason = x.GradingStopReason
	row.Grades = evaly.GradeCounts{Skipped: 1}
	s := &c.CandidateExecution
	s.State = e.Manifest.State
	s.PlannedSlots = 2
	s.Attempts = 2
	s.InfrastructureStops = 1
	s.PartialGrading = 1
	s.Grades.Skipped = 1
	invalidateExecution(c)
	resealEvaluation(t, &optimizer.Evaluation{Experiment: e, Comparison: c})
	r = resealSearch(t, r)
	// Act
	_, err1 := evaly.RestoreExperiment(*e)
	_, err2 := optimizer.RestoreResult(r, cfg.Codec)
	// Assert
	if err1 == nil || err2 == nil {
		t.Fatalf(
			"serial execution %s -> %s, RestoreExperiment: %v RestoreResult: %v",
			x.Status,
			second.Status,
			err1,
			err2,
		)
	}
}
func TestRestorePairCause(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	original := cfg.Evaluate
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		if req.Phase != "holdout" {
			return original(ctx, req)
		}
		left, err := fixtures.CalculationConfig(req.ExperimentID, "good", "")
		if err != nil {
			t.Fatal(err)
		}
		left.Dataset = req.Dataset
		left.Plan.Concurrency = 1
		left.Plan.StopOnInfrastructure = true
		left.Plan.Seed = 0
		right := left
		right.ID = "peer"
		g := right.Graders[0].(evaly.GraderFunc[fixtures.Calculation, fixtures.CalculationOutput, int])
		g.Evaluate = func(context.Context, evaly.View[fixtures.Calculation, fixtures.CalculationOutput, int]) (evaly.Grade, error) {
			return evaly.Grade{}, evaly.ErrInvalid
		}
		right.Graders = []evaly.Grader[fixtures.Calculation, fixtures.CalculationOutput, int]{g}
		a, _, err := evaly.RunPaired(ctx, left, right, "pair")
		return a, err
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = optimizer.RestoreResult(r, cfg.Codec); err != nil {
		t.Fatal("control", err)
	}
	e := r.Holdout
	s := e.Manifest.PairSchedule
	if len(s.Slots) != 1 || s.Slots[0].Second != e.Manifest.ID || e.Trials[0].Status != evaly.InfrastructureStop {
		t.Fatal("fixture", s, e.Trials)
	}
	s.Baseline, s.Candidate = s.Candidate, s.Baseline
	s.Slots[0].First, s.Slots[0].Second = s.Slots[0].Second, s.Slots[0].First
	resealEvaluation(t, &optimizer.Evaluation{Experiment: e, Comparison: r.HoldoutComparison})
	r = resealSearch(t, r)
	// Act.
	_, err1 := evaly.RestoreExperiment(*e)
	_, err2 := optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err1 == nil || err2 == nil {
		t.Fatalf(
			"first=%t slots=%d workers=%d state=%s experiment=%v search=%v",
			s.Slots[0].First == e.Manifest.ID,
			len(s.Slots),
			s.Concurrency,
			e.Trials[0].Status,
			err1,
			err2,
		)
	}
}
func TestRestoreSetupRetry(t *testing.T) {
	// Arrange
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fixtures.CalculationConfig(r.Holdout.Manifest.ID, "good", "")
	if err != nil {
		t.Fatal(err)
	}
	b.Dataset = cfg.Split.Holdout
	b.Plan.Concurrency = 1
	b.Plan.Repeats = 2
	b.Plan.MaxAttempts = 1
	l := b.Lifecycle.(evaly.LifecycleFuncs[*fixtures.Environment])
	orig := l.PrepareFunc
	attempt := 0
	l.PrepareFunc = func(ctx context.Context, id string) (*fixtures.Environment, error) {
		attempt++
		if attempt == 1 {
			return nil, evaly.ErrInvalid
		}
		return orig(ctx, id)
	}
	b.Lifecycle = l
	p, err := evaly.Run(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	e := p.Record()
	if len(e.Trials) != 2 || e.Trials[0].Status != evaly.SetupError || e.Trials[0].Cleanup.State != "completed" ||
		e.Trials[1].Status != evaly.Completed {
		t.Fatal("fixture")
	}
	e.Manifest.Plan.MaxAttempts = 2
	resealEvaluation(t, &optimizer.Evaluation{Experiment: &e, Comparison: r.HoldoutComparison})
	// Act
	_, err = evaly.RestoreExperiment(e)
	// Assert.
	if err == nil {
		t.Fatal("missing retry before next serial dispatch")
	}
}
func TestRestoreConcurrentStops(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	original := cfg.Evaluate
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		if req.Phase != "holdout" {
			return original(ctx, req)
		}
		rc, err := fixtures.CalculationConfig(req.ExperimentID, "good", "")
		if err != nil {
			t.Fatal(err)
		}
		rc.Dataset = req.Dataset
		rc.Plan.Repeats = 3
		rc.Plan.Concurrency = 2
		stopped, cancel := context.WithCancel(ctx)
		cancel()
		return evaly.Run(stopped, rc)
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = optimizer.RestoreResult(r, cfg.Codec); err != nil {
		t.Fatal("control", err)
	}
	e, c := r.Holdout, r.HoldoutComparison
	rc, err := fixtures.CalculationConfig(e.Manifest.ID, "good", "")
	if err != nil {
		t.Fatal(err)
	}
	rc.Dataset = cfg.Split.Holdout
	rc.Plan = e.Manifest.Plan
	live, err := evaly.Run(t.Context(), rc)
	if err != nil {
		t.Fatal(err)
	}
	other, err := evaly.Compare(cfg.HoldoutBaseline, live, cfg.Objective, cfg.Gate)
	if err != nil {
		t.Fatal(err)
	}
	e.Trials[2] = live.Record().Trials[2]
	c.Trials[c.BaselineExecution.Attempts+2] = other.Trials[other.BaselineExecution.Attempts+2]
	s := &c.CandidateExecution
	s.Started++
	s.Dispatched++
	s.Completed++
	s.Cancelled--
	s.PartialGrading--
	s.Grades.Scored++
	s.Grades.Skipped--
	resealEvaluation(t, &optimizer.Evaluation{Experiment: e, Comparison: c})
	r = resealSearch(t, r)
	// Act.
	_, err1 := evaly.RestoreExperiment(*e)
	_, err2 := optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err1 == nil || err2 == nil {
		t.Fatalf(
			"workers=%d first=%s second=%s third=%s experiment=%v search=%v",
			e.Manifest.Plan.Concurrency,
			e.Trials[0].Reason,
			e.Trials[1].Reason,
			e.Trials[2].Status,
			err1,
			err2,
		)
	}
}
func TestExecutionSearchMixedPair(t *testing.T) {
	// Arrange.
	control, err := optimizer.Search(t.Context(), searchConfig(t, 30))
	if err != nil {
		t.Fatal(err)
	}
	cfg := searchConfig(t, 30)
	a, err := fixtures.CalculationConfig(control.History[0].Experiment.Manifest.ID, "good", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Plan.Concurrency, a.Plan.Seed, a.Plan.StopOnInfrastructure = 1, 0, true
	a.Dataset = cfg.Split.Calibration
	b := a
	b.ID = "base"
	clean, _, err := evaly.RunPaired(t.Context(), a, b, "same")
	if err != nil {
		t.Fatal(err)
	}
	life := b.Lifecycle.(evaly.LifecycleFuncs[*fixtures.Environment])
	life.CleanupFunc = func(context.Context, *fixtures.Environment) error { return evaly.ErrInvalid }
	b.Lifecycle = life
	skipped, dirty, err := evaly.RunPaired(t.Context(), a, b, "same")
	if err != nil || skipped.Record().Trials[0].Status != evaly.InfrastructureStop {
		t.Fatal(err)
	}
	cfg.CalibrationBaseline = dirty
	orig := cfg.Evaluate
	holdout := 0
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		if req.ExperimentID == a.ID {
			return clean, nil
		}
		if req.Phase == "holdout" {
			holdout++
		}
		return orig(ctx, req)
	}
	// Act.
	result, err := optimizer.Search(t.Context(), cfg)
	// Assert.
	if holdout > 0 || result.Winner != "" || result.State != "stopped" {
		t.Fatalf("search err=%v winner=%t holdout=%d state=%s", err, result.Winner != "", holdout, result.State)
	}
}
func TestRestoreUsageAfterGraderStop(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	original := cfg.Evaluate
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		if req.Phase != "holdout" {
			return original(ctx, req)
		}
		c, err := fixtures.CalculationConfig(req.ExperimentID, "good", "")
		if err != nil {
			t.Fatal(err)
		}
		c.Dataset, c.Budget, c.Plan.StopOnInfrastructure = req.Dataset, req.Budget, true
		run, cancel := context.WithCancel(ctx)
		defer cancel()
		g := c.Graders[0].(evaly.GraderFunc[fixtures.Calculation, fixtures.CalculationOutput, int])
		g.Evaluate = func(context.Context, evaly.View[fixtures.Calculation, fixtures.CalculationOutput, int]) (evaly.Grade, error) {
			cancel()
			return evaly.Grade{Usage: evaly.Usage{Known: true}}, evaly.ErrInvalid
		}
		c.Graders[0] = g
		g.Identity.ID = "two"
		c.Graders = append(c.Graders, g)
		return evaly.Run(run, c)
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = optimizer.RestoreResult(r, cfg.Codec); err != nil {
		t.Fatal("control", err)
	}
	e, c := r.Holdout, r.HoldoutComparison
	x := &e.Trials[0]
	if x.UsageError != "" || x.GradingStopReason != "grading_cancelled" || len(x.Grades) != 1 ||
		x.Grades[0].Status != evaly.GraderError {
		t.Fatal(x)
	}
	x.UsageError = "grading_cancelled"
	c.Trials[c.BaselineExecution.Attempts].UsageError = x.UsageError
	c.CandidateExecution.UsageErrors++
	resealEvaluation(t, &optimizer.Evaluation{Experiment: e, Comparison: c})
	r = resealSearch(t, r)
	// Act.
	_, a := evaly.RestoreExperiment(*e)
	_, b := optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if a == nil || b == nil {
		t.Fatalf("accepted usageError=%s after stop on first grader error exp=%v search=%v", x.UsageError, a, b)
	}
}
func TestRestoreKnownPair(t *testing.T) {
	for _, external := range []bool{false, true} {
		checkRestoreKnownPair(t, external)
	}
}
func checkRestoreKnownPair(t *testing.T, external bool) {
	t.Helper()
	// Arrange.
	proto, err := optimizer.Search(t.Context(), searchConfig(t, 30))
	if err != nil {
		t.Fatal(err)
	}
	cfg := searchConfig(t, 30)
	a, err := fixtures.CalculationConfig(proto.History[1].Experiment.Manifest.ID, "good", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Dataset = cfg.Split.Calibration
	a.Plan.Concurrency = 1
	a.Plan.StopOnInfrastructure = true
	b := a
	b.ID = proto.History[0].Experiment.Manifest.ID
	l := b.Lifecycle.(evaly.LifecycleFuncs[*fixtures.Environment])
	l.CleanupFunc = func(context.Context, *fixtures.Environment) error { return evaly.ErrInvalid }
	b.Lifecycle = l
	second, first, err := evaly.RunPaired(t.Context(), a, b, "pair")
	if err != nil {
		t.Fatal(err)
	}
	cfg.CalibrationBaseline = first
	old := cfg.Evaluate
	cfg.Evaluate = func(ctx context.Context, req optimizer.EvaluationRequest[recipe, fixtures.Calculation, int]) (evaly.Experiment, error) {
		if req.ExperimentID == b.ID {
			return first, nil
		}
		if req.ExperimentID == a.ID {
			return second, nil
		}
		return old(ctx, req)
	}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = optimizer.RestoreResult(r, cfg.Codec); err != nil {
		t.Fatal(err)
	}
	ex := r.History[0].Experiment
	if ex.Trials[0].Cleanup.State != "failed" || r.History[1].Experiment.Trials[0].Status != evaly.InfrastructureStop {
		t.Fatal("fixture")
	}
	ex.Trials[0].Cleanup = evaly.CleanupStatus{State: "completed"}
	resealEvaluation(t, &r.History[0])
	fresh, err := evaly.RestoreExperiment(*ex)
	if err != nil {
		t.Fatal(err)
	}
	remote := fresh
	if external {
		remote = copyPairBaseline(t, fresh)
	}
	r.Provenance.CalibrationBaseline = remote.Revision()
	self, err := evaly.Compare(remote, fresh, cfg.Objective, cfg.Gate)
	if err != nil {
		t.Fatal(err)
	}
	r.History[0].Comparison = &self
	mixed := r.History[1].Comparison
	mixed.Baseline = remote.Revision()
	mixed.BaselineExecution = self.BaselineExecution
	mixed.BaselineAggregate.CleanupFailures = 0
	mixed.Trials[0] = self.Trials[0]
	resealComparison(t, mixed)
	r = resealSearch(t, r)
	// Act.
	restored, err := optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatalf(
			"accepted impossible pair in search: first=%+v second=%+v winner=%s",
			restored.History[1].Comparison.BaselineExecution,
			restored.History[1].Comparison.CandidateExecution,
			restored.Winner,
		)
	}
}

func copyPairBaseline(t *testing.T, exp evaly.Experiment) evaly.Experiment {
	t.Helper()
	baseline := exp.Record()
	baseline.Manifest.Finished = baseline.Manifest.Finished.Add(time.Second)
	resealEvaluation(t, &optimizer.Evaluation{Experiment: &baseline, Comparison: &evaly.Comparison{}})
	remote, err := evaly.RestoreExperiment(baseline)
	if err != nil {
		t.Fatal(err)
	}
	return remote
}
