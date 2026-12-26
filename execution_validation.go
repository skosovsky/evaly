package evaly

import "slices"

const (
	reasonCancelledBeforePrepare  = "cancelled_before_prepare"
	reasonCriticalEvidenceLoss    = "critical_evidence_loss"
	reasonCancelledBeforeDispatch = "cancelled_before_dispatch"
	reasonDispatchClaimFailure    = "dispatch_claim_failure"
	reasonTargetCancelled         = "target_cancelled"
	reasonInvalidUsage            = "invalid_usage"
	reasonProjectionUnavailable   = "projection_unavailable"
	reasonReservationFailure      = "reservation_failure"
	reasonReconciliationFailure   = "reconciliation_failure"

	queuedState    = "queued"
	preparingState = "preparing"
	runningState   = "running"
	terminalState  = "terminal"
)

func validateExperimentManifest(m ExperimentManifest) error {
	if m.Version != experimentWireRevision {
		return ErrUnsupported
	}
	if !validArtifactID(m.ID) || m.Provenance.Target == "" || m.Dataset == "" || m.Mode != controlledMode ||
		m.Projection == "" ||
		m.CapturePolicy == "" ||
		len(m.Cases) == 0 {
		return ErrInvalid
	}
	if err := validatePlan(m.Plan); err != nil {
		return err
	}
	if len(m.Cases) > 1000000/m.Plan.Repeats {
		return ErrInvalid
	}
	if err := validatePairSchedule(m); err != nil {
		return err
	}
	if m.Lifecycle.Fixture == "" || m.Lifecycle.Reset == "" ||
		(m.Lifecycle.Isolation != Isolated && m.Lifecycle.Isolation != SerialShared) {
		return ErrInvalid
	}
	if m.Started.IsZero() || m.Finished.Before(m.Started) || m.OutputCodec.ID == "" || m.OutputCodec.Version == "" ||
		m.CaptureMaxEvents <= 0 ||
		m.CaptureMaxBytes <= 0 ||
		!slices.Equal(m.States, []string{"planned", runningState, m.State}) {
		return ErrInvalid
	}
	if err := validateProvenance(m.Provenance); err != nil {
		return err
	}
	return nil
}

func experimentCases(m ExperimentManifest) (map[string]string, error) {
	cases := map[string]string{}
	for _, c := range m.Cases {
		if c.ID == "" || c.Revision == "" || cases[c.ID] != "" {
			return nil, ErrConflict
		}
		cases[c.ID] = c.Revision
	}
	return cases, nil
}

func validateExperimentTrials(r ExperimentRecord, cases map[string]string) error {
	m := r.Manifest
	seen := map[string]bool{}
	for _, t := range r.Trials {
		if seen[t.ID] || t.Seed != m.Plan.Seed+int64(t.Repeat) || cases[t.CaseID] == "" ||
			cases[t.CaseID] != t.CaseRevision ||
			t.Repeat < 0 ||
			t.Repeat >= m.Plan.Repeats ||
			t.Attempt < 0 ||
			t.Attempt >= m.Plan.MaxAttempts {
			return ErrInvalid
		}
		seen[t.ID] = true
		if err := validateTrialRecord(t); err != nil {
			return err
		}
	}
	return nil
}

func experimentGraders(m ExperimentManifest) (map[string]GraderRevision, error) {
	if len(m.Graders) == 0 {
		return nil, ErrInvalid
	}
	graderIDs := map[string]GraderRevision{}
	for _, g := range m.Graders {
		if g.ID == "" || g.Implementation == "" || g.Rubric == "" {
			return nil, ErrInvalid
		}
		if _, ok := graderIDs[g.ID]; ok {
			return nil, ErrConflict
		}
		graderIDs[g.ID] = g
	}
	return graderIDs, nil
}

func validateTrialGrading(r ExperimentRecord, graderIDs map[string]GraderRevision) error {
	schedule := newStopSchedule(r.Manifest)
	for _, trial := range r.Trials {
		if len(trial.Grades)+len(trial.SkippedGraders) != len(graderIDs) {
			return ErrIncomplete
		}
		row := trialSummary(r.Manifest, trial, "")
		schedule.observe(r.Manifest, row)
		if !validGradingSummary(row, r.Manifest.Plan.StopOnInfrastructure) ||
			!validTrialInputs(trial, row, r.Manifest) {
			return ErrInvalid
		}
	}
	if !schedule.valid() {
		return ErrConflict
	}
	return nil
}

func validateExperimentAttempts(r ExperimentRecord, graderIDs map[string]GraderRevision) error {
	m := r.Manifest
	slots := map[string]int{}
	attempts := map[string]map[int]TrialRecord{}
	for _, t := range r.Trials {
		key := t.CaseID + "/" + identityPart(t.Repeat)
		slots[key]++
		if attempts[key] == nil {
			attempts[key] = map[int]TrialRecord{}
		}
		if _, exists := attempts[key][t.Attempt]; exists {
			return ErrConflict
		}
		attempts[key][t.Attempt] = t
		if t.ID != m.ID+"/"+t.CaseID+"/"+identityPart(t.Repeat)+"/"+identityPart(t.Attempt) {
			return ErrConflict
		}
		graded := map[string]bool{}
		for _, g := range t.Grades {
			if expected, ok := graderIDs[g.Revision.ID]; !ok || expected != g.Revision || graded[g.Revision.ID] {
				return ErrConflict
			}
			graded[g.Revision.ID] = true
		}
	}
	if err := validateAttemptContinuity(attempts); err != nil {
		return err
	}
	return validateExperimentSlots(r, slots)
}

func validateTrialRecord(t TrialRecord) error {
	if !finiteNonnegative(t.TargetUsage.Units) {
		return ErrInvalid
	}
	if err := validateTrialCleanup(t); err != nil {
		return err
	}
	full := slices.Equal(t.States, []string{queuedState, preparingState, runningState, "collecting", terminalState})
	if !slices.Equal(t.States, []string{queuedState, terminalState}) &&
		!slices.Equal(t.States, []string{queuedState, preparingState, terminalState}) &&
		!full {
		return ErrInvalid
	}
	if !validDispatch(t.Status, len(t.States) > 2, full) {
		return ErrInvalid
	}
	if (len(t.States) == 2) != (t.Cleanup.State == cleanupNotNeeded) {
		return ErrInvalid
	}
	switch t.Status {
	case Completed, TargetError, SetupError, Cancelled, BudgetExhausted, InfrastructureStop:
	default:
		return ErrUnsupported
	}
	if err := ValidateEvidence(t.Evidence); err != nil {
		return err
	}
	for _, g := range t.Grades {
		if err := ValidateGrade(g); err != nil {
			return err
		}
	}
	return nil
}
func validateTrialCleanup(t TrialRecord) error {
	switch t.Cleanup.State {
	case cleanupNotNeeded:
		if len(t.States) != 2 {
			return ErrInvalid
		}
	case completedState:
		if t.Cleanup.Reason != "" {
			return ErrInvalid
		}
	case failedState:
		if t.Cleanup.Reason == "" {
			return ErrInvalid
		}
	default:
		return ErrUnsupported
	}
	return nil
}

func (t TrialSummary) reachedEvidenceCheck() bool {
	return t.Status == Completed || t.Status == Cancelled && t.Dispatched && t.Reason != reasonTargetCancelled
}

func validTrialInputs(t TrialRecord, row TrialSummary, m ExperimentManifest) bool {
	if (!row.Dispatched || t.UsageError == reasonInvalidUsage) && (t.TargetUsage.Known || t.TargetUsage.Units != 0) {
		return false
	}
	if row.reachedEvidenceCheck() {
		missing := m.CriticalEvidence && t.Evidence.State != sealedState
		if missing != (t.Reason == reasonCriticalEvidenceLoss) {
			return false
		}
	}
	for i, g := range t.Grades {
		if !g.Dispatched || g.Revision != m.Graders[i] ||
			m.Plan.StopOnInfrastructure && g.Status == GraderError && i+1 < len(t.Grades) {
			return false
		}
	}
	for i, g := range t.SkippedGraders {
		if g.Reason != t.GradingStopReason || g.Revision != m.Graders[len(t.Grades)+i] {
			return false
		}
	}
	return true
}

// Mirror finalizeTrialGrading for both source records and stored diagnostics.
func validGradingSummary(t TrialSummary, stopOnError bool) bool {
	count := graderCount(t.Grades)
	if count <= 0 || !validTrialReason(t) || stopOnError && t.Grades.Errors > 1 {
		return false
	}
	calls := count - t.Grades.Skipped
	if t.Status == Completed && t.Grades.Skipped == 0 && t.UsageError == "" {
		return t.GradingState == gradingComplete && t.GradingStopReason == "" && t.Reason != reasonCriticalEvidenceLoss
	}
	if t.GradingState != gradingPartial || t.GradingStopReason == "" {
		return false
	}
	if !t.Dispatched {
		if t.Status == InfrastructureStop && !stopOnError {
			return false
		}
		if t.UsageError != "" {
			return calls == 0 && t.Reason == reasonCancelledBeforeDispatch && t.UsageError == "release_failure" &&
				t.GradingStopReason == t.UsageError
		}
		return calls == 0 && t.GradingStopReason == t.Reason
	}
	return validDispatchedGrading(t, calls, stopOnError)
}

func validTrialReason(t TrialSummary) bool {
	switch t.Status {
	case SetupError:
		if t.Started {
			return t.Reason == "setup_failure"
		}
		return t.Reason == "codec_failure" || t.Reason == "unsupported_case_evidence"
	case InfrastructureStop:
		return t.Reason == string(InfrastructureStop)
	case BudgetExhausted:
		return t.Reason == reasonReservationFailure || t.Reason == reasonDispatchClaimFailure
	case TargetError:
		return t.Reason == "target_failure"
	case Completed:
		return t.Reason == "" || t.Reason == "unspecified" || t.Reason == reasonCriticalEvidenceLoss
	case Cancelled:
		if t.Dispatched {
			return t.Reason == reasonTargetCancelled || t.Reason == gradingCancelled ||
				t.Reason == reasonCriticalEvidenceLoss
		}
		if !t.Started {
			return t.Reason == reasonCancelledBeforePrepare
		}
		return t.Reason == "setup_cancelled" || t.Reason == reasonCancelledBeforeDispatch ||
			t.Reason == reasonReservationFailure || t.Reason == reasonDispatchClaimFailure
	default:
		return false
	}
}

func validDispatchedGrading(t TrialSummary, calls int, stopOnError bool) bool {
	stop, usage := t.GradingStopReason, t.UsageError
	targetUsage := usage == reasonInvalidUsage || usage == reasonReconciliationFailure
	if t.Status == TargetError || t.Reason == reasonTargetCancelled {
		return calls == 0 && (usage == "" && stop == t.Reason || targetUsage && stop == usage)
	}
	if t.Reason == reasonCriticalEvidenceLoss {
		return calls == 0 && stop == reasonProjectionUnavailable && (usage == stop || targetUsage) &&
			(t.Status == Completed || !stopOnError)
	}
	if targetUsage && stopOnError {
		// Cancellation can race a failed target settlement before the error is recorded.
		if t.Status == Cancelled {
			return calls == 0 && stop == gradingCancelled && usage == reasonReconciliationFailure
		}
		return calls == 0 && usage == stop
	}
	if usage != "" && !targetUsage && usage != stop {
		return false
	}
	return validGraderStop(t, calls, stopOnError)
}

func validGraderStop(t TrialSummary, calls int, stopOnError bool) bool {
	stop, usage := t.GradingStopReason, t.UsageError
	if stopOnError && t.Grades.Errors > 0 && stop != string(InfrastructureStop) && stop != gradingCancelled &&
		stop != "grader_reconciliation_failure" {
		return false
	}
	switch stop {
	case string(InfrastructureStop):
		return t.Status == Completed && usage == "" && t.Grades.Skipped > 0 && t.Grades.Errors == 1 &&
			stopOnError
	case gradingCancelled:
		// An accounting error from cancellation is recorded before the next
		// grader call. An error that ended grading leaves no such call.
		if usage == gradingCancelled && (t.Grades.Skipped == 0 || stopOnError && t.Grades.Errors > 0) {
			return false
		}
		return t.Status == Cancelled
	case reasonInvalidUsage, reasonReconciliationFailure:
		return t.Status == Completed && usage == stop && t.Grades.Skipped == 0
	case "grader_reconciliation_failure":
		return calls > 0 && usage != ""
	case "grader_release_failure":
		return t.Status == Cancelled && t.Grades.Skipped > 0 && usage != ""
	case reasonProjectionUnavailable, "grader_budget_exhausted", "grader_dispatch_claim_failure":
		return t.Grades.Skipped > 0 && usage != ""
	default:
		return false
	}
}

func validateAttemptContinuity(attempts map[string]map[int]TrialRecord) error {
	for _, attemptSet := range attempts {
		for attempt := range len(attemptSet) {
			trial, ok := attemptSet[attempt]
			if !ok {
				return ErrInvalid
			}
			if attempt < len(attemptSet)-1 && (trial.Status != SetupError || trial.Cleanup.State != completedState) {
				return ErrInvalid
			}
		}
	}
	return nil
}

func validateExperimentSlots(r ExperimentRecord, slots map[string]int) error {
	m := r.Manifest
	if m.PairSchedule != nil {
		for _, slot := range m.PairSchedule.Slots {
			if slots[slot.CaseID+"/"+identityPart(slot.Repeat)] == 0 {
				return ErrIncomplete
			}
		}
	}
	if m.State != sealedState {
		return nil
	}
	for _, cs := range m.Cases {
		for repeat := range m.Plan.Repeats {
			if slots[cs.ID+"/"+identityPart(repeat)] == 0 {
				return ErrIncomplete
			}
		}
	}
	for _, t := range r.Trials {
		if t.Status == Cancelled || t.Status == BudgetExhausted || t.Status == InfrastructureStop {
			return ErrIncomplete
		}
	}
	return nil
}

func validDispatch(status TrialStatus, started, dispatched bool) bool {
	if dispatched && !started {
		return false
	}
	switch status {
	case Completed, TargetError:
		return dispatched
	case SetupError:
		return !dispatched
	case BudgetExhausted:
		return started && !dispatched
	case InfrastructureStop:
		return !started
	case Cancelled:
		return true
	default:
		return true // unknown statuses are rejected separately
	}
}

// A worker observing shared cancellation cannot start another slot. Before
// the last actual start, every interrupted slot must still occupy a worker.
// Within a pair the second side always follows the first on the same worker.
type stopSchedule struct {
	indices map[string]int
	slots   [][2]slotProgress
	workers int
	cause   TrialStatus
	mixed   bool
	paired  bool
}

type slotProgress struct {
	started, skipped, stopped bool
	pending                   int16
}

func newStopSchedule(m ExperimentManifest) *stopSchedule {
	s := &stopSchedule{
		indices: make(map[string]int, len(m.Cases)),
		slots:   make([][2]slotProgress, len(m.Cases)*m.Plan.Repeats),
		workers: m.Plan.Concurrency,
		cause:   "", mixed: false, paired: m.PairSchedule != nil,
	}
	if m.Lifecycle.Isolation == SerialShared {
		s.workers = 1
	}
	for i, cs := range m.Cases {
		s.indices[cs.ID] = i * m.Plan.Repeats
	}
	return s
}

func (s *stopSchedule) observe(m ExperimentManifest, t TrialSummary) {
	n := s.indices[t.CaseID] + t.Repeat
	side := 0
	if s.paired && m.PairSchedule.Slots[n].First != t.ExperimentID {
		side = 1
	}
	p := &s.slots[n][side]
	// Count retries due and observed without relying on serialization order.
	if t.Attempt > 0 {
		p.pending--
	}
	if t.Status == SetupError && t.Cleanup.State == completedState && t.Attempt+1 < m.Plan.MaxAttempts {
		p.pending++
	}
	if t.Status == InfrastructureStop || t.Reason == reasonCancelledBeforePrepare {
		p.skipped = true
		s.mixed = s.mixed || s.cause != "" && s.cause != t.Status
		s.cause = t.Status
		return
	}
	p.started = true
	p.stopped = p.stopped || m.Plan.StopOnInfrastructure && t.triggersStop(m.Plan)
}

func (t TrialSummary) triggersStop(p RunPlan) bool {
	return t.Cleanup.State == failedState || t.Grades.Errors > 0 || t.UsageError != "" ||
		t.Status == BudgetExhausted || t.Status == SetupError && (!t.Started || t.Attempt+1 == p.MaxAttempts) ||
		t.Status == Cancelled && t.Reason != reasonTargetCancelled
}

func (p slotProgress) interrupted() bool {
	// Missing a retry after successful cleanup implies shared cancellation.
	return p.stopped || p.skipped || p.pending != 0
}

func (p slotProgress) absent() bool { return !p.started && !p.skipped }

func (s *stopSchedule) valid() bool {
	if s.mixed {
		return false
	}
	occupied := 0
	cause := false
	var peer peerStopWindow
	for _, pair := range s.slots {
		a, b := pair[0], pair[1]
		active := a.started || b.started
		if active && occupied >= s.workers || a.interrupted() && b.started {
			return false
		}
		cause = cause || a.stopped || b.stopped
		if s.paired {
			peer.observe(a, b, s.workers-occupied)
		}
		if a.interrupted() || b.interrupted() {
			occupied++
		}
	}
	return s.cause != InfrastructureStop || cause || peer.before || peer.after
}

// An unseen peer may stop before a skipped second side or after a
// successful first side. Only the latter needs another worker if a
// later slot starts, since a skipped side already counts as occupied.
type peerStopWindow struct{ before, after bool }

func (w *peerStopWindow) observe(a, b slotProgress, available int) {
	if a.started || b.started {
		w.after = w.after && available > 1
	}
	if available > 0 {
		w.before = w.before || (a.absent() && b.skipped && !b.started)
		w.after = w.after || (a.started && !a.interrupted() && b.absent())
	}
}
