package evaly

import (
	"math"
	"slices"

	"github.com/skosovsky/evaly/internal/wirecontract"
)

// GradeCounts counts individual grader results, independently of case measurements.
type GradeCounts struct {
	Scored               int `json:"scored"`
	NotApplicable        int `json:"not_applicable"`
	InsufficientEvidence int `json:"insufficient_evidence"`
	Errors               int `json:"grader_error"`
	Skipped              int `json:"skipped"`
}

// ExecutionSummary includes every attempt, even those that never reached the target.
type ExecutionSummary struct {
	State               string      `json:"state"`
	Started             int         `json:"started"`
	AssertionPolicy     string      `json:"assertion_policy"`
	PlannedSlots        int         `json:"planned_slots"`
	Attempts            int         `json:"attempts"`
	Dispatched          int         `json:"dispatched"`
	Completed           int         `json:"completed"`
	SetupErrors         int         `json:"setup_error"`
	TargetErrors        int         `json:"target_error"`
	Cancelled           int         `json:"cancelled"`
	BudgetExhausted     int         `json:"budget_exhausted"`
	InfrastructureStops int         `json:"infrastructure_stop"`
	CleanupFailures     int         `json:"cleanup_failures"`
	UsageErrors         int         `json:"usage_errors"`
	PartialGrading      int         `json:"partial_grading"`
	Grades              GradeCounts `json:"grades"`
}

func gradeCounts(t TrialRecord) GradeCounts {
	var counts GradeCounts
	counts.Skipped = len(t.SkippedGraders)
	for _, g := range t.Grades {
		switch g.Status {
		case Scored:
			counts.Scored++
		case NotApplicable:
			counts.NotApplicable++
		case InsufficientEvidence:
			counts.InsufficientEvidence++
		case GraderError:
			counts.Errors++
		}
	}
	return counts
}

func trialSummary(m ExperimentManifest, t TrialRecord, side string) TrialSummary {
	return TrialSummary{
		Started:           slices.Contains(t.States, preparingState),
		Side:              side,
		ExperimentID:      m.ID,
		TrialID:           t.ID,
		CaseID:            t.CaseID,
		CaseRevision:      t.CaseRevision,
		Target:            m.Provenance.Target,
		Fixture:           m.Lifecycle.Fixture,
		Reset:             m.Lifecycle.Reset,
		EvidenceRevision:  t.Evidence.Revision,
		Repeat:            t.Repeat,
		Attempt:           t.Attempt,
		Seed:              t.Seed,
		Status:            t.Status,
		Cleanup:           CleanupSummary{State: t.Cleanup.State, Reason: wirecontract.TrialCode(t.Cleanup.Reason)},
		Dispatched:        slices.Contains(t.States, runningState),
		Reason:            wirecontract.TrialCode(t.Reason),
		GradingState:      t.GradingState,
		GradingStopReason: wirecontract.TrialCode(t.GradingStopReason),
		UsageError:        wirecontract.TrialCode(t.UsageError),
		Grades:            gradeCounts(t),
	}
}

func (s *ExecutionSummary) add(t TrialSummary) {
	s.Attempts++
	if t.Started {
		s.Started++
	}
	if t.Dispatched {
		s.Dispatched++
	}
	switch t.Status {
	case Completed:
		s.Completed++
	case SetupError:
		s.SetupErrors++
	case TargetError:
		s.TargetErrors++
	case Cancelled:
		s.Cancelled++
	case BudgetExhausted:
		s.BudgetExhausted++
	case InfrastructureStop:
		s.InfrastructureStops++
	}
	if t.Cleanup.State == failedState {
		s.CleanupFailures++
	}
	if t.UsageError != "" {
		s.UsageErrors++
	}
	if t.GradingState == gradingPartial {
		s.PartialGrading++
	}
	s.Grades.Scored += t.Grades.Scored
	s.Grades.NotApplicable += t.Grades.NotApplicable
	s.Grades.InsufficientEvidence += t.Grades.InsufficientEvidence
	s.Grades.Errors += t.Grades.Errors
	s.Grades.Skipped += t.Grades.Skipped
}

func (s *ExecutionSummary) failures() Aggregate {
	var a Aggregate
	a.SetupFailures = s.SetupErrors
	a.TargetFailures = s.TargetErrors
	a.GraderFailures = s.Grades.Errors
	a.CleanupFailures = s.CleanupFailures
	a.Excluded = []Exclusion{}
	return a
}

func collectExecution(c *Comparison, r ExperimentRecord, side string) ExecutionSummary {
	var s ExecutionSummary
	s.State = r.Manifest.State
	s.AssertionPolicy = r.Manifest.Plan.AssertionPolicy
	s.PlannedSlots = len(r.Manifest.Cases) * r.Manifest.Plan.Repeats
	for _, tr := range r.Trials {
		row := trialSummary(r.Manifest, tr, side)
		s.add(row)
		c.Trials = append(c.Trials, row)
	}
	return s
}

// ValidateExecution checks the comparison revision, per-side counts and the
// candidate snapshot without running an objective. The baseline is referenced
// by revision only. Its summary rows can be checked for internal consistency.
func (c Comparison) ValidateExecution(candidate Experiment) error {
	if c.Version != ComparisonVersion {
		return ErrUnsupported
	}
	if c.Candidate == "" || c.Candidate != candidate.Revision() || !executionRevision(c.Baseline) {
		return ErrConflict
	}
	revision := c.Revision
	c.Revision = ""
	raw, err := canonical(c)
	if err != nil || digest(raw) != revision {
		return ErrConflict
	}
	n := len(c.Trials) - len(candidate.record.Trials)
	if n < 0 || c.BaselineExecution.Attempts != n {
		return ErrConflict
	}
	var expected Comparison
	expected.CandidateExecution = collectExecution(&expected, candidate.record, "candidate")
	if c.CandidateExecution != expected.CandidateExecution || !slices.Equal(c.Trials[n:], expected.Trials) {
		return ErrConflict
	}
	if c.Baseline == c.Candidate &&
		(c.validateBaseline(candidate) != nil || slices.Contains(c.Reasons, "incompatible_manifests") && candidate.record.Manifest.CompatibleWith(candidate.record.Manifest)) {
		return ErrConflict
	}
	if !consistentBaseline(c.Trials[:n], c.BaselineExecution) ||
		!c.consistentEvidence(candidate.record, c.Trials[:n]) ||
		!sameFailures(c.BaselineExecution, c.BaselineAggregate) ||
		!sameFailures(c.CandidateExecution, c.CandidateAggregate) {
		return ErrConflict
	}
	if !c.validDecision() || !c.consistentMeasurements(candidate.record.Manifest, c.Trials[:n]) {
		return ErrConflict
	}
	return nil
}

func (c Comparison) consistentEvidence(candidate ExperimentRecord, rows []TrialSummary) bool {
	critical := candidate.Manifest.CriticalEvidence && !slices.Contains(c.Reasons, "incompatible_manifests")
	for _, t := range rows {
		critical = critical || t.Reason == reasonCriticalEvidenceLoss
	}
	if !critical {
		return true
	}
	lost := make(map[string]bool, len(candidate.Trials))
	for _, t := range candidate.Trials {
		lost[t.Evidence.Revision] = t.Evidence.State != sealedState
	}
	for _, t := range rows {
		if !t.reachedEvidenceCheck() {
			continue
		}
		missing := t.Reason == reasonCriticalEvidenceLoss
		if previous, ok := lost[t.EvidenceRevision]; ok && previous != missing {
			return false
		}
		lost[t.EvidenceRevision] = missing
	}
	return true
}

func sameFailures(s ExecutionSummary, a Aggregate) bool {
	return s.SetupErrors == a.SetupFailures && s.TargetErrors == a.TargetFailures &&
		s.Grades.Errors == a.GraderFailures && s.CleanupFailures == a.CleanupFailures
}

func consistentBaseline(rows []TrialSummary, want ExecutionSummary) bool {
	var got ExecutionSummary
	got.State = want.State
	got.AssertionPolicy = want.AssertionPolicy
	ids := make(map[string]bool, len(rows))
	for _, row := range rows {
		if graderCount(row.Grades) > math.MaxInt/len(rows) || !validBaselineRow(row, rows[0]) ||
			hasAttempt(ids, row.TrialID) {
			return false
		}
		ids[row.TrialID] = row.Status == SetupError && row.Cleanup.State == completedState
		if row.Attempt == 0 {
			got.PlannedSlots++
		}
		got.add(row)
	}
	for _, row := range rows {
		if row.Attempt > 0 &&
			!ids[row.ExperimentID+"/"+row.CaseID+"/"+identityPart(row.Repeat)+"/"+identityPart(row.Attempt-1)] {
			return false
		}
	}
	if got.State == sealedState && (got.Cancelled+got.BudgetExhausted+got.InfrastructureStops > 0) {
		return false
	}
	if got.State == incompleteState && got.PlannedSlots < want.PlannedSlots {
		got.PlannedSlots = want.PlannedSlots
	}
	return got == want && validCoordinates(rows, want) && consistentGradingPlan(rows)
}

// Without a baseline manifest, at least one stop policy must explain every row.
func consistentGradingPlan(rows []TrialSummary) bool {
	stop, proceed := true, true
	for _, row := range rows {
		stop = stop && validGradingSummary(row, true)
		proceed = proceed && validGradingSummary(row, false)
	}
	return stop || proceed
}

func hasAttempt(attempts map[string]bool, id string) bool {
	_, found := attempts[id]
	return found
}

func validBaselineRow(row, first TrialSummary) bool {
	if !validExecutionIdentity(row) || row.Side != "baseline" || row.ExperimentID != first.ExperimentID ||
		row.TrialID != row.ExperimentID+"/"+row.CaseID+"/"+identityPart(row.Repeat)+"/"+identityPart(row.Attempt) {
		return false
	}
	if !validCleanupSummary(row) || row.Target != first.Target ||
		row.Fixture != first.Fixture ||
		row.Reset != first.Reset {
		return false
	}
	if !validDispatch(row.Status, row.Started, row.Dispatched) {
		return false
	}
	if wirecontract.TrialCode(row.Cleanup.Reason) != row.Cleanup.Reason ||
		wirecontract.TrialCode(row.Reason) != row.Reason ||
		wirecontract.TrialCode(row.UsageError) != row.UsageError ||
		wirecontract.TrialCode(row.GradingStopReason) != row.GradingStopReason {
		return false
	}
	return graderCount(row.Grades) == graderCount(first.Grades) && graderCount(row.Grades) > 0
}

func graderCount(g GradeCounts) int {
	total := 0
	for _, n := range [...]int{g.Scored, g.Errors, g.InsufficientEvidence, g.NotApplicable, g.Skipped} {
		if n < 0 || n > math.MaxInt-total {
			return -1
		}
		total += n
	}
	return total
}

func validCleanupSummary(t TrialSummary) bool {
	if t.Started == (t.Cleanup.State == cleanupNotNeeded) {
		return false
	}
	switch t.Cleanup.State {
	case cleanupNotNeeded:
		return !t.Started
	case completedState:
		return t.Cleanup.Reason == ""
	case failedState:
		return t.Cleanup.Reason != ""
	default:
		return false
	}
}

func (c Comparison) consistentMeasurements(m ExperimentManifest, rows []TrialSummary) bool {
	if (c.Uncertainty != nil) != (c.MatchedCases > 0) ||
		(c.Uncertainty != nil && c.Uncertainty.Cases != c.MatchedCases) {
		return false
	}
	if c.MatchedCases != len(c.Pairs) || c.MatchedEligible > len(m.Cases) ||
		c.MatchedMeansAvailable != (c.MatchedCases > 0) ||
		!validCoverage(c.MatchedCases, c.MatchedEligible, c.MatchedCoverage) {
		return false
	}
	if c.Verdict == GateInvalid && slices.Contains(c.Reasons, "incompatible_manifests") {
		return c.MatchedEligible == 0 && emptyQuality(c.BaselineAggregate) && emptyQuality(c.CandidateAggregate)
	}
	if !c.samePlan(m, rows) {
		return false
	}
	if c.Verdict == GateInvalid && emptyQuality(c.BaselineAggregate) && emptyQuality(c.CandidateAggregate) {
		return c.MatchedCases == 0
	}
	forced := map[string]bool{}
	return c.validAggregate(c.BaselineAggregate, c.CandidateAggregate, len(m.Cases), rows, forced) &&
		c.validAggregate(
			c.CandidateAggregate,
			c.BaselineAggregate,
			len(m.Cases),
			c.Trials[len(rows):],
			forced,
		) && len(forced) <= len(m.Cases)-c.MatchedEligible &&
		c.validPairs(m)
}

func emptyQuality(a Aggregate) bool {
	return a.Eligible == 0 && a.Scored == 0 && !a.MeanAvailable && a.Coverage == 0 && len(a.Excluded) == 0
}

func validCoverage(n, total int, coverage float64) bool {
	if total == 0 {
		return n == 0 && coverage == 0
	}
	return n >= 0 && n <= total && coverage == float64(n)/float64(total)
}

func (c Comparison) validAggregate(a, other Aggregate, cases int, rows []TrialSummary, forced map[string]bool) bool {
	excluded := make(map[string]string, len(a.Excluded))
	for _, x := range a.Excluded {
		excluded[x.CaseID] = x.Reason
	}
	// Only setup failures can be retried. The final attempt of each repeat
	// must be measurable before any host objective can score the case.
	final := make(map[string]TrialSummary, len(rows))
	for _, t := range rows {
		key := t.CaseID + "/" + identityPart(t.Repeat)
		if prev, ok := final[key]; !ok || t.Attempt > prev.Attempt {
			final[key] = t
		}
	}
	peer := map[string]string{}
	for _, x := range other.Excluded {
		peer[x.CaseID] = x.Reason
	}
	for _, t := range final {
		reason := excluded[t.CaseID]
		missing := summaryUnavailable(t)
		if missing == "" || reason != "" && (t.Repeat != 0 || reason == missing) {
			continue
		}
		if reason == "" || peer[t.CaseID] != reason {
			return false
		}
		forced[t.CaseID] = true
	}

	return a.Scored+len(a.Excluded) == cases && a.Eligible == c.MatchedEligible && a.MeanAvailable == (a.Scored > 0) &&
		validCoverage(a.Scored, a.Eligible, a.Coverage)
}

func (c Comparison) validPairs(m ExperimentManifest) bool {
	matched := map[string]bool{}
	for _, cs := range m.Cases {
		matched[cs.ID] = true
	}
	reasons := map[string]string{}
	common := 0
	for _, a := range []Aggregate{c.BaselineAggregate, c.CandidateAggregate} {
		seen := map[string]bool{}
		for _, x := range a.Excluded {
			if _, ok := matched[x.CaseID]; !ok || seen[x.CaseID] || x.Reason == "" {
				return false
			}
			if reasons[x.CaseID] == x.Reason {
				common++
			}
			reasons[x.CaseID] = x.Reason
			seen[x.CaseID] = true
			matched[x.CaseID] = false
		}
	}
	n := 0
	for _, cs := range m.Cases {
		if matched[cs.ID] {
			if n >= len(c.Pairs) || c.Pairs[n].CaseID != cs.ID {
				return false
			}
			n++
		}
	}
	return n == len(c.Pairs) && len(m.Cases)-common <= c.MatchedEligible
}

func (c Comparison) samePlan(m ExperimentManifest, rows []TrialSummary) bool {
	if schedule := m.PairSchedule; schedule != nil &&
		(len(rows) == 0 || rows[0].ExperimentID != schedule.Baseline && rows[0].ExperimentID != schedule.Candidate) {
		return false
	}
	b := c.BaselineExecution
	if m.Lifecycle.Isolation != Isolated || b.State != sealedState || m.State != sealedState ||
		b.PlannedSlots != c.CandidateExecution.PlannedSlots ||
		b.AssertionPolicy != m.Plan.AssertionPolicy {
		return false
	}
	cases, err := experimentCases(m)
	if err != nil {
		return false
	}
	schedule := newStopSchedule(m)
	for _, t := range rows {
		if t.Seed != m.Plan.Seed+int64(t.Repeat) || cases[t.CaseID] == "" || cases[t.CaseID] != t.CaseRevision ||
			t.Repeat >= m.Plan.Repeats ||
			t.Attempt >= m.Plan.MaxAttempts ||
			t.Fixture != m.Lifecycle.Fixture ||
			t.Reset != m.Lifecycle.Reset ||
			graderCount(t.Grades) != len(m.Graders) || !validGradingSummary(t, m.Plan.StopOnInfrastructure) ||
			t.Reason == reasonCriticalEvidenceLoss && !m.CriticalEvidence {
			return false
		}
		schedule.observe(m, t)
	}
	if m.PairSchedule != nil && rows[0].ExperimentID != m.ID {
		for _, t := range c.Trials[len(rows):] {
			schedule.observe(m, t)
		}
	}
	return schedule.valid()
}

// Check the gate using only stored measurements. Eligibility and measurements
// are application callbacks and must never run during restore.
func (c Comparison) validDecision() bool {
	if c.Unit != comparisonUnit || validateGatePolicy(c.Objective, c.Policy) != nil || !c.validPairValues() {
		return false
	}
	if c.Verdict == GateInvalid {
		return c.validInvalidDecision()
	}
	if c.MeasurementDiagnostic != nil || !c.validInterval() {
		return false
	}
	want := c
	want.Reasons = nil
	comparisonGate(&want, c.Policy, c.Objective)
	return want.Verdict == c.Verdict && slices.Equal(want.Reasons, c.Reasons)
}

func (c Comparison) validInvalidDecision() bool {
	if len(c.Reasons) != 1 || c.UncertaintyReason != "comparison_invalid" || c.MatchedEligible != 0 ||
		len(c.Pairs) != 0 || !emptyQuality(c.BaselineAggregate) || !emptyQuality(c.CandidateAggregate) {
		return false
	}
	if (c.Reasons[0] == "measurement_contract_invalid") != (c.MeasurementDiagnostic != nil) || !c.validDiagnostic() {
		return false
	}
	switch c.Reasons[0] {
	case "objective_identity_changed",
		"measurement_contract_invalid",
		"incompatible_manifests",
		"eligibility_contract_error",
		"eligibility_contract_invalid":
		return true
	default:
		return false
	}
}

func (c Comparison) validPairValues() bool {
	var b, v, d float64
	for i, p := range c.Pairs {
		if p.Difference != p.Candidate-p.Baseline || p.Candidate < c.Objective.Minimum ||
			p.Candidate > c.Objective.Maximum ||
			p.Baseline < c.Objective.Minimum ||
			p.Baseline > c.Objective.Maximum {
			return false
		}
		b = meanStep(b, p.Baseline, i+1)
		v = meanStep(v, p.Candidate, i+1)
		d = meanStep(d, p.Difference, i+1)
	}
	return b == c.MatchedBaselineMean && v == c.MatchedCandidateMean && d == c.Delta &&
		c.validMean(c.BaselineAggregate, b) && c.validMean(c.CandidateAggregate, v)
}

func (c Comparison) validMean(a Aggregate, matched float64) bool {
	if !a.MeanAvailable {
		return a.Mean == 0
	}
	if a.Mean < c.Objective.Minimum || a.Mean > c.Objective.Maximum || a.Scored < c.MatchedCases || a.Scored < 1 {
		return false
	}
	if a.Scored == c.MatchedCases {
		return a.Mean == matched
	}
	// Bound the unknown contribution of unpaired cases. Account for rounding
	// when the online means were calculated in different orders.
	share := float64(c.MatchedCases) / float64(a.Scored)
	low := matched*share + c.Objective.Minimum*(1-share)
	high := matched*share + c.Objective.Maximum*(1-share)
	const rounding = 0x1p-49
	margin := max(
		math.Abs(c.Objective.Minimum),
		math.Abs(c.Objective.Maximum),
	)*(rounding*float64(a.Scored)) + math.SmallestNonzeroFloat64*float64(
		a.Scored,
	)
	return a.Mean >= low-margin && a.Mean <= high+margin
}

func (c Comparison) validInterval() bool {
	if len(c.Pairs) == 0 {
		return c.Uncertainty == nil && c.UncertaintyReason == "no_matched_cases"
	}
	u := c.Uncertainty
	if u == nil || u.Lower > u.Upper || u.Unit != comparisonUnit || u.Confidence != bootstrapConfidence ||
		u.Method != "paired_case_bootstrap_percentile_pcg_v2" {
		return false
	}
	low, high := c.Pairs[0].Difference, c.Pairs[0].Difference
	for _, pair := range c.Pairs[1:] {
		low = min(low, pair.Difference)
		high = max(high, pair.Difference)
	}
	if u.Lower < low || u.Upper > high {
		return false
	}
	if len(c.Pairs) == 1 {
		return u.Limitation == singleLimitation && u.Lower == c.Delta && u.Upper == c.Delta &&
			c.UncertaintyReason == "one_independent_case_degenerate"
	}
	if u.Limitation != pairedLimitation {
		return false
	}
	if u.Lower == u.Upper {
		return c.UncertaintyReason == "constant_sample_degenerate"
	}
	return c.UncertaintyReason == "independent_representative_cases_assumed"
}

func executionRevision(value string) bool {
	const revisionLength = 64
	if len(value) != revisionLength {
		return false
	}
	for _, v := range value {
		if (v < '0' || v > '9') && (v < 'a' || v > 'f') {
			return false
		}
	}
	return true
}

func validExecutionIdentity(t TrialSummary) bool {
	return validArtifactID(t.ExperimentID) && t.CaseID != "" && t.CaseRevision != "" && t.Target != "" &&
		t.Fixture != "" && t.Reset != "" && executionRevision(t.EvidenceRevision) && t.Repeat >= 0 && t.Repeat < 10000 && t.Attempt >= 0 && t.Attempt < 100
}

// validateBaseline compares the baseline execution summary and all its attempts
// with an independently restored original. It does not invoke an objective.
func (c Comparison) validateBaseline(baseline Experiment) error {
	if c.Baseline == "" || c.Baseline != baseline.Revision() {
		return ErrConflict
	}
	var expected Comparison
	n := len(baseline.record.Trials)
	if n > len(c.Trials) || collectExecution(&expected, baseline.record, "baseline") != c.BaselineExecution ||
		!slices.Equal(c.Trials[:n], expected.Trials) {
		return ErrConflict
	}
	return nil
}

func (c Comparison) validDiagnostic() bool {
	d := c.MeasurementDiagnostic
	if d == nil {
		return true
	}
	for _, t := range c.Trials {
		if t.Side == d.Side && t.CaseID == d.CaseID && t.Repeat == d.Repeat {
			if t.Status == Completed && t.UsageError == "" && t.GradingState == gradingComplete {
				return true
			}
		}
	}
	return false
}

func validCoordinates(rows []TrialSummary, want ExecutionSummary) bool {
	if want.PlannedSlots <= 0 || want.PlannedSlots > 1000000 {
		return false
	}
	revisions := map[string]string{}
	repeats := 0
	for _, t := range rows {
		if t.Seed-int64(t.Repeat) != rows[0].Seed-int64(rows[0].Repeat) {
			return false
		}
		if rev := revisions[t.CaseID]; rev != "" && rev != t.CaseRevision {
			return false
		}
		revisions[t.CaseID] = t.CaseRevision
		repeats = max(repeats, t.Repeat+1)
	}
	if want.State == sealedState {
		return len(revisions)*repeats == want.PlannedSlots
	}
	return len(revisions)*repeats <= want.PlannedSlots
}

func summaryUnavailable(t TrialSummary) string {
	switch {
	case t.Status != Completed:
		return string(t.Status)
	case t.UsageError != "":
		return "usage_error"
	case t.GradingState != gradingComplete:
		return "grading_incomplete"
	default:
		return ""
	}
}

// ValidateExperiments checks both original execution snapshots and verifies
// compatibility against their manifests without running application callbacks.
func (c Comparison) ValidateExperiments(baseline, candidate Experiment) error {
	if err := c.ValidateExecution(candidate); err != nil {
		return err
	}
	if err := c.validateBaseline(baseline); err != nil {
		return err
	}
	if !c.consistentPair(baseline.record.Manifest, candidate.record.Manifest) {
		return ErrConflict
	}
	if baseline.record.Manifest.CompatibleWith(candidate.record.Manifest) == slices.Contains(
		c.Reasons,
		"incompatible_manifests",
	) {
		return ErrConflict
	}
	return nil
}

// Both snapshots have already been validated individually, including the
// deterministic order derived from the schedule identities, seed and cases.
func (c Comparison) consistentPair(a, b ExperimentManifest) bool {
	if a.PairID == "" || a.PairID != b.PairID || a.ID == b.ID || a.PairSchedule.Baseline != b.PairSchedule.Baseline ||
		a.PairSchedule.Candidate != b.PairSchedule.Candidate || !pairedConfigurationCompatible(a, b) {
		return true
	}
	schedule := newStopSchedule(a)
	for _, row := range c.Trials {
		if row.Repeat < 0 || row.Repeat >= a.Plan.Repeats {
			return false
		}
		schedule.observe(a, row)
	}
	return schedule.valid()
}

// ValidateBaselinePlan checks an already validated comparison against a plan
// known from a compatible comparison with the same baseline. It does not prove
// that the two comparisons share a baseline or validate artifact revisions.
func (c Comparison) ValidateBaselinePlan(plan, candidate ExperimentManifest) error {
	if plan.CompatibleWith(candidate) == slices.Contains(c.Reasons, "incompatible_manifests") {
		return ErrConflict
	}
	if plan.PairSchedule == nil {
		return nil
	}
	if len(c.Trials) == 0 || validateExperimentManifest(plan) != nil || validateExperimentManifest(candidate) != nil {
		return ErrInvalid
	}
	plan.ID = c.Trials[0].ExperimentID
	if plan.ID != plan.PairSchedule.Baseline && plan.ID != plan.PairSchedule.Candidate {
		return ErrConflict
	}
	if !c.consistentPair(plan, candidate) {
		return ErrConflict
	}
	return nil
}
