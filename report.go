package evaly

import (
	"cmp"
	"fmt"
	"strings"
)

// Report renders execution separately from measured quality and matched pairs.
func Report(c Comparison) string {
	var b strings.Builder
	valid := c.Revision != "" && (c.Verdict == GatePass || c.Verdict == GateFail || c.Verdict == GateInconclusive)
	verdict := "unavailable"
	if valid || c.Verdict == GateInvalid && c.Revision != "" {
		verdict = string(c.Verdict)
	}
	fmt.Fprintf(
		&b,
		"evaly %s\nbaseline: %s\ncandidate: %s\n",
		verdict,
		cmp.Or(c.Baseline, "unavailable"),
		cmp.Or(c.Candidate, "unavailable"),
	)
	o, p := c.Objective, c.Policy
	if o.ID == "" || o.Revision == "" {
		b.WriteString("objective unavailable\n")
	} else {
		fmt.Fprintf(
			&b,
			"objective %s@%s rule=%s unit=%s direction=%s scale=%s independent unit=%s\n",
			o.ID,
			o.Revision,
			cmp.Or(o.AssertionPolicy, "not_applicable"),
			o.Unit,
			o.Direction,
			o.ScaleRevision,
			c.Unit,
		)
	}
	if p.Revision == "" {
		b.WriteString("gate unavailable\n")
	} else {
		fmt.Fprintf(
			&b,
			"gate %s quality=%g max_regression=%g min_coverage=%g min_matched_coverage=%g min_cases=%d bootstrap=%d\n",
			p.Revision,
			p.QualityThreshold,
			p.MaximumRegression,
			p.MinimumCoverage,
			p.MinimumMatchedCoverage,
			p.MinimumMatchedCases,
			p.BootstrapSamples,
		)
	}
	reportSide(&b, "baseline", c.BaselineExecution, c.BaselineAggregate, valid)
	reportSide(&b, "candidate", c.CandidateExecution, c.CandidateAggregate, valid)
	reportMatched(&b, c, valid)
	for _, t := range c.Trials {
		reportTrial(&b, t)
	}
	for _, reason := range c.Reasons {
		fmt.Fprintf(&b, "reason: %s\n", reason)
	}
	if d := c.MeasurementDiagnostic; d != nil {
		fmt.Fprintf(&b, "measurement %s case=%s repeat=%d category=%s\n", d.Side, d.CaseID, d.Repeat, d.Category)
	}
	return b.String()
}

func reportSide(b *strings.Builder, name string, s ExecutionSummary, a Aggregate, valid bool) {
	if s.PlannedSlots == 0 {
		fmt.Fprintf(b, "%s execution unavailable\n", name)
		return
	}
	fmt.Fprintf(
		b,
		"%s execution plan=%s slots=%d attempts=%d started=%d dispatched=%d undispatched=%d completed=%d setup=%d target=%d cancelled=%d budget_exhausted=%d infrastructure_stop=%d cleanup=%d usage_errors=%d partial_grading=%d\n",
		name,
		s.AssertionPolicy,
		s.PlannedSlots,
		s.Attempts,
		s.Started,
		s.Dispatched,
		s.Attempts-s.Dispatched,
		s.Completed,
		s.SetupErrors,
		s.TargetErrors,
		s.Cancelled,
		s.BudgetExhausted,
		s.InfrastructureStops,
		s.CleanupFailures,
		s.UsageErrors,
		s.PartialGrading,
	)
	fmt.Fprintf(b, "%s grades %s\n", name, gradeLine(s.Grades))
	if !valid {
		fmt.Fprintf(b, "%s measured cases unavailable coverage unavailable observed mean unavailable\n", name)
		return
	}
	fmt.Fprintf(
		b,
		"%s measured cases scored %d/%d coverage %s observed mean %s\n",
		name,
		a.Scored,
		a.Eligible,
		availableMean(a.Coverage, a.Eligible > 0),
		availableMean(a.Mean, a.MeanAvailable),
	)
	for _, x := range a.Excluded {
		fmt.Fprintf(b, "%s excluded case %s: %s\n", name, x.CaseID, x.Reason)
	}
}

func gradeLine(g GradeCounts) string {
	return fmt.Sprintf(
		"scored=%d grader_error=%d not_applicable=%d insufficient_evidence=%d skipped=%d",
		g.Scored,
		g.Errors,
		g.NotApplicable,
		g.InsufficientEvidence,
		g.Skipped,
	)
}

func reportTrial(b *strings.Builder, t TrialSummary) {
	fmt.Fprintf(
		b,
		"%s trial %s case %s revision %s seed %d target %s fixture %s reset %s evidence revision %s repeat=%d attempt=%d\n",
		t.Side,
		t.TrialID,
		t.CaseID,
		t.CaseRevision,
		t.Seed,
		t.Target,
		t.Fixture,
		t.Reset,
		t.EvidenceRevision,
		t.Repeat,
		t.Attempt,
	)
	fmt.Fprintf(
		b,
		"  status=%s started=%t dispatched=%t reason=%s cleanup=%s cleanup_reason=%s usage_error=%s grading=%s grading_stop=%s %s\n",
		t.Status,
		t.Started,
		t.Dispatched,
		t.Reason,
		t.Cleanup.State,
		t.Cleanup.Reason,
		t.UsageError,
		t.GradingState,
		t.GradingStopReason,
		gradeLine(t.Grades),
	)
}

func reportMatched(b *strings.Builder, c Comparison, valid bool) {
	if !valid {
		b.WriteString(
			"comparison unavailable matched unavailable coverage unavailable baseline mean unavailable candidate mean unavailable delta unavailable interval unavailable\n",
		)
		return
	}
	fmt.Fprintf(
		b,
		"matched %d/%d coverage %s baseline mean %s candidate mean %s delta %s uncertainty %s\n",
		c.MatchedCases,
		c.MatchedEligible,
		availableMean(c.MatchedCoverage, c.MatchedEligible > 0),
		availableMean(c.MatchedBaselineMean, c.MatchedMeansAvailable),
		availableMean(c.MatchedCandidateMean, c.MatchedMeansAvailable),
		availableMean(c.Delta, c.MatchedMeansAvailable),
		c.UncertaintyReason,
	)
	for _, p := range c.Pairs {
		fmt.Fprintf(b, "case %s: %.3f -> %.3f (delta %.3f)\n", p.CaseID, p.Baseline, p.Candidate, p.Difference)
	}
	if u := c.Uncertainty; u != nil {
		fmt.Fprintf(b, "%s: [%.3f, %.3f] n=%d cases %s\n", u.Method, u.Lower, u.Upper, u.Cases, u.Limitation)
	} else {
		b.WriteString("interval unavailable\n")
	}
}

func availableMean(value float64, available bool) string {
	if !available {
		return "unavailable"
	}
	return fmt.Sprintf("%.3f", value)
}
