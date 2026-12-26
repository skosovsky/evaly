package evaly

import (
	"slices"

	"github.com/skosovsky/evaly/internal/replayproof"
)

// ReassessmentMetrics separates measurements of retained grades from the
// comparison v4 artifact. Execution counts always describe the original runs.
type ReassessmentMetrics struct {
	BaselineExecution, CandidateExecution            ExecutionSummary
	BaselineAggregate, CandidateAggregate            Aggregate
	Trials                                           []TrialSummary
	Verdict                                          GateVerdict
	Reasons                                          []string
	MatchedEligible, MatchedCases                    int
	MatchedCoverage                                  float64
	MatchedMeansAvailable                            bool
	MatchedBaselineMean, MatchedCandidateMean, Delta float64
	Pairs                                            []CaseDifference
	Uncertainty                                      *Interval
	UncertaintyReason                                string
	MeasurementDiagnostic                            *MeasurementDiagnostic
}

type retainedObjective struct {
	Objective

	side replayproof.Side[Assessment]
}

func (o retainedObjective) Measure(t TrialRecord) (Measurement, error) {
	if reason := o.side.Skips[t.ID]; reason != "" {
		return Measurement{Present: false, Value: 0, Reason: reason}, nil
	}
	a, ok := o.side.Assessments[t.ID]
	if !ok {
		return Measurement{}, ErrCorrupt
	}
	if a.State != gradingComplete {
		return Measurement{Present: false, Value: 0, Reason: "assessment_partial"}, nil
	}
	switch obj := o.Objective.(type) {
	case NumericObjective:
		return obj.measureGrades(a.Grades)
	case AssertionObjective:
		return obj.measureGrades(a.Grades)
	default:
		return Measurement{}, ErrUnsupported
	}
}

// MeasureReassessment is the computation used by replay.Loader.Compare.
// It requires the module-internal proof produced by the verified loader.
func MeasureReassessment(
	baseline, candidate Experiment,
	policy ComparisonPolicy,
	proof replayproof.Pair[Assessment, GraderRevision],
) (ReassessmentMetrics, error) {
	if err := ValidateReplayPair(baseline, candidate); err != nil {
		return ReassessmentMetrics{}, err
	}
	objective, err := policy.Resolve()
	if err != nil {
		return ReassessmentMetrics{}, err
	}
	base, other, plan := proof.Inputs()
	if err = ValidateGraderRevisions(plan); err != nil {
		return ReassessmentMetrics{}, err
	}
	id := objective.Identity()
	if isNumericObjective(objective) &&
		!slices.ContainsFunc(plan, func(g GraderRevision) bool { return g.ID == id.SourceGrader }) {
		return ReassessmentMetrics{}, ErrInvalid
	}
	b, cv := baseline.record, candidate.record
	c := comparisonRecord(baseline, candidate, policy.Gate)
	c.Objective = id
	c.BaselineExecution = collectExecution(&c, b, "baseline")
	c.CandidateExecution = collectExecution(&c, cv, "candidate")
	c.BaselineAggregate = c.BaselineExecution.failures()
	c.CandidateAggregate = c.CandidateExecution.failures()
	left, right := retainedObjective{objective, base}, retainedObjective{objective, other}
	c, err = measureComparison(c, b, cv, left, right)
	if err != nil {
		return ReassessmentMetrics{}, err
	}
	return ReassessmentMetrics{
		BaselineExecution:     c.BaselineExecution,
		CandidateExecution:    c.CandidateExecution,
		BaselineAggregate:     c.BaselineAggregate,
		CandidateAggregate:    c.CandidateAggregate,
		Trials:                c.Trials,
		Verdict:               c.Verdict,
		Reasons:               c.Reasons,
		MatchedEligible:       c.MatchedEligible,
		MatchedCases:          c.MatchedCases,
		MatchedCoverage:       c.MatchedCoverage,
		MatchedMeansAvailable: c.MatchedMeansAvailable,
		MatchedBaselineMean:   c.MatchedBaselineMean,
		MatchedCandidateMean:  c.MatchedCandidateMean,
		Delta:                 c.Delta,
		Pairs:                 c.Pairs,
		Uncertainty:           c.Uncertainty,
		UncertaintyReason:     c.UncertaintyReason,
		MeasurementDiagnostic: c.MeasurementDiagnostic,
	}, nil
}
