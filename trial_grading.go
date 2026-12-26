package evaly

import "context"

const gradingCancelled = "grading_cancelled"

type trialGrading[I, O, R, E any] struct {
	config    RunConfig[I, O, R, E]
	ctx       context.Context
	run       *runControl
	index     int
	evidence  EvidenceRecord
	record    *TrialRecord
	encoded   []byte
	encodeErr error
}

func gradeTrial[I, O, R, E any](
	ctx context.Context, run *runControl,
	c RunConfig[I, O, R, E],
	index int,
	output O,
	evidence EvidenceRecord,
	record *TrialRecord,
) {
	var grading trialGrading[I, O, R, E]
	grading.config = c
	grading.ctx = ctx
	grading.run = run
	grading.index = index
	grading.evidence = evidence
	grading.record = record
	if !run.admit(ctx) {
		grading.fail(gradingCancelled)
		return
	}
	grading.encoded, grading.encodeErr = c.OutputCodec.Encode(output)
	for _, grader := range c.Graders {
		if !grading.evaluate(grader) {
			break
		}
	}
}
func (g *trialGrading[I, O, R, E]) freshView() (View[I, O, R], error) {
	var zero View[I, O, R]
	if g.encodeErr != nil {
		return zero, g.encodeErr
	}
	original, err := g.config.Dataset.CaseAt(g.index)
	if err != nil {
		return zero, err
	}
	output, err := g.config.OutputCodec.Decode(append([]byte(nil), g.encoded...))
	if err != nil {
		return zero, err
	}
	evidence, err := cloneJSON(g.evidence)
	if err != nil {
		return zero, err
	}
	return g.config.Project(g.ctx, original, output, evidence)
}
func (g *trialGrading[I, O, R, E]) interrupted() bool {
	if g.run.admit(g.ctx) {
		return false
	}
	g.record.Status = Cancelled
	g.record.Reason = gradingCancelled
	g.record.GradingStopReason = gradingCancelled
	return true
}

func (g *trialGrading[I, O, R, E]) fail(reason string) bool {
	g.interrupted()
	return g.accountingFailure(reason)
}

func (g *trialGrading[I, O, R, E]) accountingFailure(reason string) bool {
	g.run.fail()
	g.record.GradingStopReason = reason
	if g.record.UsageError == "" {
		g.record.UsageError = reason
	}
	return false
}
func (g *trialGrading[I, O, R, E]) reserve(rev GraderRevision) (Reservation, bool) {
	var reservation Reservation
	if g.config.Budget == nil {
		return reservation, true
	}
	var err error
	reservation, err = g.config.Budget.Reserve(
		g.ctx,
		g.record.ID+"/grader/"+rev.ID,
		g.config.Plan.GraderUnits,
	)
	if err != nil {
		return reservation, g.fail("grader_budget_exhausted")
	}
	if g.interrupted() {
		g.run.fail()
		ctx, done := context.WithTimeout(context.WithoutCancel(g.run.ctx), g.config.Plan.CleanupTimeout)
		defer done()
		if err = g.config.Budget.Release(ctx, reservation); err != nil || ctx.Err() != nil {
			return reservation, g.fail("grader_release_failure")
		}
		return reservation, g.fail(gradingCancelled)
	}
	if err = g.config.Budget.Claim(g.ctx, reservation); err != nil {
		return reservation, g.fail("grader_dispatch_claim_failure")
	}
	return reservation, true
}
func (g *trialGrading[I, O, R, E]) evaluate(grader Grader[I, O, R]) bool {
	if !g.run.admit(g.ctx) {
		return g.fail(gradingCancelled)
	}
	view, err := g.freshView()
	if err != nil {
		return g.fail("projection_unavailable")
	}
	rev := grader.Revision()
	if !g.run.admit(g.ctx) {
		return g.fail(gradingCancelled)
	}
	reservation, allowed := g.reserve(rev)
	if !allowed {
		return false
	}
	if !g.run.admit(g.ctx) {
		return g.fail(gradingCancelled)
	}
	// ValidateRunConfig checked the full plan. Admit exactly one call with
	// this grader’s isolated view and keep any valid paid response.
	result, err := grader.Grade(g.ctx, view)
	grade := normalizeGrade(result, rev, true, err)
	if g.interrupted() || grade.Status == GraderError {
		g.run.fail()
	}
	g.record.Grades = append(g.record.Grades, grade)
	if !g.reconcile(reservation, grade) {
		return false
	}
	return g.record.Status == Completed && (!g.config.Plan.StopOnInfrastructure || grade.Status != GraderError)
}
func (g *trialGrading[I, O, R, E]) reconcile(reservation Reservation, grade Grade) bool {
	if g.config.Budget == nil {
		return true
	}
	overrun := grade.Usage.Known && grade.Usage.Units > reservation.Units
	if overrun {
		g.run.fail()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(g.run.ctx), g.config.Plan.CleanupTimeout)
	defer cancel()
	err := g.config.Budget.Reconcile(ctx, reservation, grade.Usage)
	// A local error may already have cancelled this attempt before settlement.
	if !g.run.stop || (!overrun && grade.Status != GraderError) {
		if g.interrupted() {
			g.run.fail()
		}
	}
	if err != nil || ctx.Err() != nil || overrun {
		return g.accountingFailure("grader_reconciliation_failure")
	}
	return true
}
