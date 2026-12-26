package optimizer_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/optimizer"
)

func resealSearch(t testing.TB, r optimizer.Result) optimizer.Result {
	t.Helper()
	r.Revision = ""
	bytes, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	bytes, err = evaly.CanonicalJSON(bytes)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(bytes)
	r.Revision = hex.EncodeToString(digest[:])
	return r
}

func TestSearchRestoreRejectsRehashedFalseClaims(t *testing.T) {
	// Arrange: a valid two-candidate history with a selected winner and holdout.
	c := searchConfig(t, 30)
	result, err := optimizer.Search(context.Background(), c)
	if err != nil || result.HoldoutComparison == nil || len(result.History) != 2 {
		t.Fatal(err, result)
	}
	bytes, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	variants := map[string]func(*optimizer.Result){
		"quality_without_comparison":        func(r *optimizer.Result) { r.History[0].Comparison = nil },
		"missing_best_measured":             func(r *optimizer.Result) { r.BestMeasured = "" },
		"candidate_limit":                   func(r *optimizer.Result) { r.MaximumCandidates = 1 },
		"stopped_round_in_completed_search": func(r *optimizer.Result) { r.RoundHistory[0].State = "stopped"; r.RoundHistory[0].Reason = "deadline" },
		"holdout_wrong_comparison":          func(r *optimizer.Result) { r.HoldoutComparison = r.History[0].Comparison },
		"negative_proposal_usage":           func(r *optimizer.Result) { r.ProposalUsage.Units = -1 },
		"negative_evaluation_bound":         func(r *optimizer.Result) { r.EvaluationUnits = -1 },
		"negative_round_usage":              func(r *optimizer.Result) { r.RoundHistory[0].Usage.Units = -1 },
	}
	for name, mutate := range variants {
		t.Run(name, func(t *testing.T) {
			// Arrange: use a fresh copy; recompute the checksum after each corruption.
			var bad optimizer.Result
			if err := json.Unmarshal(bytes, &bad); err != nil {
				t.Fatal(err)
			}
			mutate(&bad)
			bad = resealSearch(t, bad)
			// Act / Assert: semantic false claims reject independently of checksum.
			if _, err := optimizer.RestoreResult(bad, c.Codec); err == nil {
				t.Fatal("accepted inconsistent search", name)
			}
		})
	}
}

func TestRestoreExecutionSummaries(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	original, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(*evaly.Comparison){
		"scored":      func(c *evaly.Comparison) { c.CandidateAggregate.Scored = 5000 },
		"matched":     func(c *evaly.Comparison) { c.MatchedCases = 4567 },
		"seed":        func(c *evaly.Comparison) { c.Trials[0].Seed++ },
		"interval":    func(c *evaly.Comparison) { c.Uncertainty.Cases++ },
		"no_interval": func(c *evaly.Comparison) { c.Uncertainty = nil },
		"partial_measurement": func(c *evaly.Comparison) {
			row := &c.Trials[0]
			row.GradingState = "partial"
			row.GradingStopReason = "grading_cancelled"
			row.Grades.Scored--
			row.Grades.Skipped++
			c.BaselineExecution.Grades = row.Grades
			c.BaselineExecution.PartialGrading++
		},
		"usage": func(c *evaly.Comparison) { c.Trials[0].UsageError = "invalid_usage"; c.BaselineExecution.UsageErrors++ },
		"dispatch": func(c *evaly.Comparison) {
			c.Trials[0].Status = evaly.SetupError
			c.BaselineExecution.Completed--
			c.BaselineExecution.SetupErrors++
			c.BaselineAggregate.SetupFailures++
		},
		"overflow": func(c *evaly.Comparison) {
			row := &c.Trials[0]
			row.Grades.Errors = math.MaxInt
			row.Grades.NotApplicable = math.MaxInt
			row.Grades.InsufficientEvidence = 2
			c.BaselineExecution.Grades = row.Grades
			c.BaselineAggregate.GraderFailures = math.MaxInt
		},
		"stale_revision": func(c *evaly.Comparison) { c.Revision = "changed" },
		"old_nested":     func(c *evaly.Comparison) { c.Version = 3 },
		"baseline":       func(c *evaly.Comparison) { c.BaselineExecution.Attempts++ },
		"candidate":      func(c *evaly.Comparison) { c.CandidateExecution.Grades.Errors++ },
		"failures":       func(c *evaly.Comparison) { c.BaselineAggregate.GraderFailures++ },
		"state":          func(c *evaly.Comparison) { c.BaselineExecution.State = "incomplete" },
		"extra_grader":   func(c *evaly.Comparison) { c.Trials[0].Grades.Scored++; c.BaselineExecution.Grades.Scored++ },
		"skipped": func(c *evaly.Comparison) {
			c.Trials[0].Grades.Scored--
			c.Trials[0].Grades.Skipped++
			c.BaselineExecution.Grades.Scored--
			c.BaselineExecution.Grades.Skipped++
		},
		"coordinate": func(c *evaly.Comparison) { c.Trials[0].CaseRevision = "other" },
		"snapshot": func(c *evaly.Comparison) {
			c.CandidateExecution.Grades.Scored++
			c.Trials[len(c.Trials)-1].Grades.Scored++
		},
	}
	for _, holdout := range []bool{false, true} {
		for name, change := range changes {
			t.Run(name, func(t *testing.T) {
				// Arrange.
				r, restoreErr := optimizer.RestoreResult(original, cfg.Codec)
				if restoreErr != nil {
					t.Fatal(restoreErr)
				}
				c := r.History[0].Comparison
				if holdout {
					c = r.HoldoutComparison
				}
				change(c)
				if name != "stale_revision" {
					resealComparison(t, c)
				}
				r = resealSearch(t, r)
				// Act.
				_, restoreErr = optimizer.RestoreResult(r, cfg.Codec)
				// Assert.
				if restoreErr == nil {
					t.Fatalf("accepted %s holdout=%v", name, holdout)
				}
			})
		}
	}
}

func resealComparison(t *testing.T, c *evaly.Comparison) {
	t.Helper()
	c.Revision = ""
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = evaly.CanonicalJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	c.Revision = hex.EncodeToString(sum[:])
}

func TestRestoreRepeatedBaseline(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := r.History[0].Comparison
	c.Trials[0].Cleanup.State = "failed"
	c.Trials[0].Cleanup.Reason = "cleanup_failure"
	c.BaselineExecution.CleanupFailures++
	c.BaselineAggregate.CleanupFailures++
	resealComparison(t, c)
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("baseline changed within history")
	}
}

func TestRestoreSearchExecutionProtocol(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	original, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"empty_pass", "unsealed", "same_revision", "invalid_gate", "policy", "changed_mean", "target", "evidence", "empty_baseline", "bad_repeat", "diagnostic", "training", "wrong_split_case"} {
		t.Run(name, func(t *testing.T) {
			r, e := optimizer.RestoreResult(original, cfg.Codec)
			if e != nil {
				t.Fatal(e)
			}
			c := r.HoldoutComparison
			switch name {
			case "empty_pass":
				c.BaselineAggregate = evaly.Aggregate{
					Eligible: 1,
					Excluded: []evaly.Exclusion{{CaseID: c.Trials[0].CaseID, Reason: "assertions_unavailable"}},
				}
				c.Pairs = nil
				c.MatchedCases = 0
				c.MatchedCoverage = 0
				c.MatchedMeansAvailable = false
				c.MatchedCandidateMean = 0
				c.MatchedBaselineMean = 0
				c.Delta = 0
				c.Uncertainty = nil
				c.UncertaintyReason = "no_matched_cases"
			case "unsealed":
				c.BaselineExecution.State = "incomplete"
				c.BaselineExecution.PlannedSlots = 1337
				c.Verdict = evaly.GateInvalid
				c.Reasons = []string{"incompatible_manifests"}
				c.MatchedEligible = 0
				c.MatchedCases = 0
				c.MatchedMeansAvailable = false
				c.MatchedCoverage = 0
				c.Uncertainty = nil
				c.Pairs = nil
				c.BaselineAggregate = evaly.Aggregate{}
				c.CandidateAggregate = evaly.Aggregate{}
			case "wrong_split_case":
				invalidateExecution(c)
				x := &c.Trials[0]
				x.CaseID = "absent"
				x.TrialID = x.ExperimentID + "/absent/0/0"
			case "training":
				r.Provenance.Training = r.History[0].Experiment.Manifest.Revision
			case "bad_repeat", "diagnostic":
				invalidateExecution(c)
				if name == "bad_repeat" {
					x := &c.Trials[0]
					x.Repeat = 7
					x.Seed += 7
					x.TrialID = x.ExperimentID + "/" + x.CaseID + "/7/0"
				} else {
					c.Reasons = []string{"measurement_contract_invalid"}
					c.MeasurementDiagnostic = &evaly.MeasurementDiagnostic{
						Side:     "candidate",
						CaseID:   "unknown",
						Category: "measurement_invalid",
					}
				}
			case "same_revision":
				r.Provenance.HoldoutBaseline = r.Provenance.CalibrationBaseline
				c.Baseline = r.Provenance.HoldoutBaseline
			case "invalid_gate":
				c.Verdict = evaly.GateFail
			case "policy":
				c.Policy.Revision = "other"
			case "target":
				c.Trials[0].Target = ""
			case "evidence":
				c.Trials[0].EvidenceRevision = ""
			case "empty_baseline":
				c.Baseline = "not-a-revision"
				r.Provenance.HoldoutBaseline = c.Baseline
			case "changed_mean":
				c.MatchedCandidateMean += 0.25
			}
			resealComparison(t, c)
			r = resealSearch(t, r)
			// Act.
			_, e = optimizer.RestoreResult(r, cfg.Codec)
			// Assert.
			if e == nil {
				t.Fatal("accepted inconsistent holdout")
			}
		})
	}
}

func TestRestoreSearchBaselineReferences(t *testing.T) {
	for _, budget := range []float64{1, 30} {
		// Arrange.
		cfg := searchConfig(t, budget)
		r, err := optimizer.Search(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		r.Provenance.HoldoutBaseline = "bad"
		if r.HoldoutComparison != nil {
			r.Provenance.HoldoutBaseline = r.History[0].Experiment.Manifest.Revision
			r.HoldoutComparison.Baseline = r.Provenance.HoldoutBaseline
			resealComparison(t, r.HoldoutComparison)
		}
		r = resealSearch(t, r)
		// Act.
		_, err = optimizer.RestoreResult(r, cfg.Codec)
		// Assert.
		if err == nil {
			t.Errorf("accepted baseline budget=%g", budget)
		}
	}
}

func invalidateExecution(c *evaly.Comparison) {
	c.Verdict = evaly.GateInvalid
	c.Reasons = []string{"incompatible_manifests"}
	c.MatchedCases = 0
	c.MatchedEligible = 0
	c.MatchedMeansAvailable = false
	c.MatchedCoverage = 0
	c.MatchedBaselineMean = 0
	c.MatchedCandidateMean = 0
	c.Delta = 0
	c.Uncertainty = nil
	c.UncertaintyReason = "comparison_invalid"
	c.Pairs = nil
	c.BaselineAggregate = evaly.Aggregate{}
	c.CandidateAggregate = evaly.Aggregate{}
}

func TestRestoreSharedCalibrationManifests(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	entry := &r.History[0]
	entry.Experiment.Manifest.Plan.Timeout++
	resealEvaluation(t, entry)
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("incompatible plans for one calibration baseline")
	}
}

func TestRestoreFalseIncompatibility(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	e := &r.History[1]
	invalidateExecution(e.Comparison)
	e.State = "incomplete"
	e.Reason = "ineligible_experiment"
	e.Quality = nil
	r.Ranking = r.Ranking[:1]
	resealComparison(t, e.Comparison)
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("contradictory claims for identical plans")
	}
}

func TestRestoreSkippedGraderIdentity(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 1)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	e := &r.History[1]
	e.Experiment.Trials[0].SkippedGraders[0].Revision = evaly.GraderRevision{}
	resealEvaluation(t, e)
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("unknown skipped grader")
	}
}

func TestRestorePreparationStatus(t *testing.T) {
	for _, change := range []string{"started_infrastructure", "unstarted_budget", "disabled_infrastructure"} {
		t.Run(change, func(t *testing.T) {
			// Arrange.
			cfg := searchConfig(t, 1)
			r, err := optimizer.Search(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			e := &r.History[1]
			x := &e.Experiment.Trials[0]
			c := e.Comparison
			row := &c.Trials[c.BaselineExecution.Attempts]
			if x.Status != evaly.BudgetExhausted || !row.Started {
				t.Fatal(x.Status)
			}
			if change != "unstarted_budget" {
				x.Status = evaly.InfrastructureStop
				x.Reason = string(x.Status)
				x.GradingStopReason = x.Reason
				x.SkippedGraders[0].Reason = x.Reason
				row.Status, row.Reason, row.GradingStopReason = x.Status, x.Reason, x.Reason
				c.CandidateExecution.BudgetExhausted--
				c.CandidateExecution.InfrastructureStops++
			}
			if change != "started_infrastructure" {
				x.States = []string{"queued", "terminal"}
				x.Cleanup = evaly.CleanupStatus{State: "not_needed"}
				row.Cleanup = evaly.CleanupSummary(x.Cleanup)
				row.Started = false
				c.CandidateExecution.Started--
			}
			if change == "disabled_infrastructure" {
				r.Reason = "deadline"
				r.RoundHistory[0].Reason = r.Reason
			}
			resealEvaluation(t, e)
			r = resealSearch(t, r)
			// Act.
			_, err = optimizer.RestoreResult(r, cfg.Codec)
			// Assert.
			if err == nil {
				t.Fatal("inconsistent preparation state")
			}
		})
	}
}

func resealEvaluation(t *testing.T, entry *optimizer.Evaluation) {
	t.Helper()
	entry.Experiment.Manifest.Revision = ""
	data, err := json.Marshal(entry.Experiment)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := evaly.CanonicalJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(canonical)
	entry.Experiment.Manifest.Revision = hex.EncodeToString(sum[:])
	entry.Comparison.Candidate = entry.Experiment.Manifest.Revision
	resealComparison(t, entry.Comparison)
}
func TestRestoreCancelledCompleteHoldout(t *testing.T) {
	// Arrange.
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := r.HoldoutComparison
	e := r.Holdout
	e.Manifest.State = "incomplete"
	e.Manifest.States[2] = "incomplete"
	x := &e.Trials[0]
	x.Status = evaly.Cancelled
	x.Reason = "grading_cancelled"
	row := &c.Trials[c.BaselineExecution.Attempts]
	row.Status = x.Status
	row.Reason = x.Reason
	c.CandidateExecution.State = e.Manifest.State
	c.CandidateExecution.Completed--
	c.CandidateExecution.Cancelled++
	invalidateExecution(c)
	resealEvaluation(t, &optimizer.Evaluation{Experiment: e, Comparison: c})
	r = resealSearch(t, r)
	// Act.
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert.
	if err == nil {
		t.Fatal("accepted interrupted grading as complete")
	}
}
func TestRestoreSkippedReason(t *testing.T) {
	for _, change := range []string{"stop_only", "all_skipped"} {
		t.Run(change, func(t *testing.T) {
			// Arrange
			cfg := searchConfig(t, 30)
			cfg.Budget = deniedGradeBudget{cfg.Budget}
			r, err := optimizer.Search(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			e := &r.History[0]
			x := &e.Experiment.Trials[0]
			c := e.Comparison
			row := &c.Trials[c.BaselineExecution.Attempts]
			if x.SkippedGraders[0].Reason != "grader_budget_exhausted" || x.UsageError != "grader_budget_exhausted" {
				t.Fatal("fixture")
			}
			x.GradingStopReason = "projection_unavailable"
			row.GradingStopReason = x.GradingStopReason
			if change == "all_skipped" {
				x.SkippedGraders[0].Reason = x.GradingStopReason
			}
			r.States = []string{"proposing", "selecting", "completed"}
			r.State = "completed"
			r.Reason = "no_selectable_candidate"
			round := &r.RoundHistory[0]
			round.State = "completed"
			round.Reason = ""
			round.ReceivedCount = 1
			round.Received = round.Received[:1]
			resealEvaluation(t, e)
			r = resealSearch(t, r)
			// Act
			_, err = optimizer.RestoreResult(r, cfg.Codec)
			// Assert
			if err == nil {
				t.Fatal("accepted completed search with grader budget refusal in UsageError and SkippedGraders")
			}
		})
	}
}
func TestRestoreCancelledBeforeDispatch(t *testing.T) {
	for _, mode := range []string{"cancelled_target_denial", "grader_denied_before_target"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange
			cfg := searchConfig(t, 1)
			r, err := optimizer.Search(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			e := &r.History[1]
			x := &e.Experiment.Trials[0]
			c := e.Comparison
			row := &c.Trials[c.BaselineExecution.Attempts]
			if x.Status != evaly.BudgetExhausted || x.GradingStopReason != "reservation_failure" ||
				x.SkippedGraders[0].Reason != "reservation_failure" {
				t.Fatal(x)
			}
			x.Status = evaly.Cancelled
			row.Status = x.Status
			c.CandidateExecution.BudgetExhausted--
			c.CandidateExecution.Cancelled++
			x.Reason = "cancelled_before_dispatch"
			row.Reason = x.Reason
			if mode == "cancelled_target_denial" {
				r.Reason = "deadline"
				r.RoundHistory[0].Reason = r.Reason
			} else {
				x.GradingStopReason = "grader_budget_exhausted"
				x.UsageError = x.GradingStopReason
				x.SkippedGraders[0].Reason = x.GradingStopReason
				row.GradingStopReason = x.GradingStopReason
				row.UsageError = x.UsageError
				c.CandidateExecution.UsageErrors++
			}
			resealEvaluation(t, e)
			r = resealSearch(t, r)
			// Act
			_, err = optimizer.RestoreResult(r, cfg.Codec)
			// Assert
			if err == nil {
				t.Fatalf(
					"accepted state=%s reason=%s trial=%s reason=%s dispatched=%t grading_stop=%s",
					r.State,
					r.Reason,
					row.Status,
					row.Reason,
					row.Dispatched,
					row.GradingStopReason,
				)
			}
		})
	}
}
func TestRestoreUnexplainedPartial(t *testing.T) {
	// Arrange
	cfg := searchConfig(t, 30)
	cfg.Budget = deniedGradeBudget{cfg.Budget}
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	e := &r.History[0]
	x := &e.Experiment.Trials[0]
	c := e.Comparison
	row := &c.Trials[c.BaselineExecution.Attempts]
	if e.Experiment.Manifest.Plan.StopOnInfrastructure || x.Status != evaly.Completed {
		t.Fatal(x)
	}
	x.GradingStopReason = "infrastructure_stop"
	x.UsageError = ""
	x.SkippedGraders[0].Reason = x.GradingStopReason
	row.GradingStopReason = x.GradingStopReason
	row.UsageError = ""
	c.CandidateExecution.UsageErrors--
	c.CandidateAggregate.Excluded[0].Reason = "grading_incomplete"
	r.States = []string{"proposing", "selecting", "completed"}
	r.State = "completed"
	r.Reason = "no_selectable_candidate"
	round := &r.RoundHistory[0]
	round.State = "completed"
	round.Reason = ""
	round.ReceivedCount = 1
	round.Received = round.Received[:1]
	resealEvaluation(t, e)
	r = resealSearch(t, r)
	// Act
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert
	if err == nil {
		t.Fatalf(
			"accepted StopOnInfrastructure=false, grades=%+v status=%s reason=%s",
			row.Grades,
			row.Status,
			row.GradingStopReason,
		)
	}
}
func TestRestoreImpossibleStop(t *testing.T) {
	for _, mode := range []string{"target_usage_despite_grades", "missed_grades_after_usage", "critical_without_loss", "grader_release_without_cancel"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange
			cfg := searchConfig(t, 30)
			r, err := optimizer.Search(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			e, c := r.Holdout, r.HoldoutComparison
			x, row := &e.Trials[0], &c.Trials[c.BaselineExecution.Attempts]
			e.Manifest.Plan.StopOnInfrastructure = mode == "target_usage_despite_grades"
			x.GradingState = "partial"
			x.UsageError = "invalid_usage"
			x.TargetUsage = evaly.Usage{}
			switch mode {
			case "critical_without_loss":
				if e.Manifest.CriticalEvidence || x.Evidence.State != "sealed" {
					t.Fatal(e.Manifest.CriticalEvidence, x.Evidence.State)
				}
				x.Reason = "critical_evidence_loss"
				x.UsageError = "projection_unavailable"
			case "grader_release_without_cancel":
				x.UsageError = "grader_release_failure"
			}
			if mode != "target_usage_despite_grades" {
				x.SkippedGraders = []evaly.SkippedGrader{{Revision: x.Grades[0].Revision, Reason: x.UsageError}}
				x.Grades = nil
				row.Grades = evaly.GradeCounts{Skipped: 1}
				c.CandidateExecution.Grades = row.Grades
			}
			x.GradingStopReason = x.UsageError
			row.UsageError, row.GradingState, row.GradingStopReason, row.Reason = x.UsageError, x.GradingState, x.GradingStopReason, x.Reason
			c.CandidateExecution.PartialGrading++
			c.CandidateExecution.UsageErrors++
			invalidateExecution(c)
			resealEvaluation(t, &optimizer.Evaluation{Experiment: e, Comparison: c})
			r = resealSearch(t, r)
			// Act
			_, err = optimizer.RestoreResult(r, cfg.Codec)
			// Assert
			if err == nil {
				t.Errorf(
					"accepted %s, state=%s, usage=%s, skipped=%d, calls=%d",
					mode,
					x.Status,
					x.UsageError,
					len(x.SkippedGraders),
					len(x.Grades),
				)
			}
		})
	}
}
func TestRestoreCriticalBaseline(t *testing.T) {
	for _, critical := range []bool{false, true} {
		checkCriticalBaseline(t, critical)
	}
}
func checkCriticalBaseline(t *testing.T, critical bool) {
	t.Helper()
	// Arrange
	cfg := searchConfig(t, 30)
	r, err := optimizer.Search(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := r.HoldoutComparison
	if r.Holdout.Manifest.CriticalEvidence || c.MatchedCases != 1 {
		t.Fatal("fixture")
	}
	r.Holdout.Manifest.CriticalEvidence = critical
	row := &c.Trials[0]
	if row.EvidenceRevision != r.Holdout.Trials[0].Evidence.Revision {
		t.Fatal("evidence")
	}
	row.Reason = "critical_evidence_loss"
	row.GradingState = "partial"
	row.UsageError = "projection_unavailable"
	row.GradingStopReason = row.UsageError
	row.Grades = evaly.GradeCounts{Skipped: 1}
	c.BaselineExecution.Grades = row.Grades
	c.BaselineExecution.UsageErrors++
	c.BaselineExecution.PartialGrading++
	c.BaselineAggregate = evaly.Aggregate{
		Eligible: 1,
		Excluded: []evaly.Exclusion{{CaseID: row.CaseID, Reason: "usage_error"}},
	}
	c.Pairs = nil
	c.Uncertainty = nil
	c.UncertaintyReason = "no_matched_cases"
	c.MatchedCases = 0
	c.MatchedCoverage = 0
	c.MatchedMeansAvailable = false
	c.MatchedBaselineMean, c.MatchedCandidateMean, c.Delta = 0, 0, 0
	c.Verdict = evaly.GateInconclusive
	c.Reasons = []string{"insufficient_matched_coverage"}
	resealEvaluation(t, &optimizer.Evaluation{Experiment: r.Holdout, Comparison: c})
	r = resealSearch(t, r)
	// Act
	_, err = optimizer.RestoreResult(r, cfg.Codec)
	// Assert
	if err == nil {
		t.Fatalf(
			"accepted %s while CriticalEvidence=%v on a compatible holdout",
			row.Reason,
			r.Holdout.Manifest.CriticalEvidence,
		)
	}
}
