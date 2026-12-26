package evaly

// ValidateReplayPair checks sealed run order, compatibility and shared stop
// chronology without evaluating an objective or producing a verdict.
func ValidateReplayPair(baseline, candidate Experiment) error {
	a, b := baseline.record, candidate.record
	m := a.Manifest
	if m.PairID == "" && b.Manifest.PairID == "" {
		if m.ID == b.Manifest.ID || m.PairSchedule != nil || b.Manifest.PairSchedule != nil ||
			!m.compatibleExecution(b.Manifest) {
			return ErrConflict
		}
		return nil
	}
	if m.PairSchedule == nil || m.PairSchedule.Baseline != m.ID || m.PairSchedule.Candidate != b.Manifest.ID ||
		!m.CompatibleWith(b.Manifest) {
		return ErrConflict
	}
	var summary Comparison
	collectExecution(&summary, a, "baseline")
	collectExecution(&summary, b, "candidate")
	if !summary.consistentPair(m, b.Manifest) {
		return ErrConflict
	}
	return nil
}
