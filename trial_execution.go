package evaly

import "context"

func prepareTrial[I, O, R, E any](
	trialctx context.Context,
	c RunConfig[I, O, R, E],
	id string,
	r *TrialRecord,
) (E, bool) {
	r.States = append(r.States, "preparing")
	env, err := c.Lifecycle.Prepare(trialctx, id)
	if err == nil && trialctx.Err() == nil {
		err = c.Lifecycle.Reset(trialctx, env)
	}
	if err != nil || trialctx.Err() != nil {
		r.Status = SetupError
		r.Reason = "setup_failure"
		if trialctx.Err() != nil {
			r.Status = Cancelled
			r.Reason = "setup_cancelled"
		}
		return env, false
	}
	return env, true
}
func cleanupTrial[I, O, R, E any](ctx context.Context, c RunConfig[I, O, R, E], env E, r *TrialRecord) {
	cleanctx, done := context.WithTimeout(context.WithoutCancel(ctx), c.Plan.CleanupTimeout)
	defer done()
	e := c.Lifecycle.Cleanup(cleanctx, env)
	if e == nil {
		e = cleanctx.Err()
	}
	r.Cleanup = CleanupStatus{State: completedState, Reason: ""}
	if e != nil {
		r.Cleanup = CleanupStatus{State: failedState, Reason: "cleanup_failure"}
	}
}

func authorizeTrial[I, O, R, E any](
	trialctx context.Context, run *runControl,
	c RunConfig[I, O, R, E],
	id string,
	r *TrialRecord,
) (Reservation, bool) {
	var reservation Reservation
	var err error
	if c.Budget != nil {
		reservation, err = c.Budget.Reserve(trialctx, id+"/target", c.Plan.DispatchUnits)
		if err != nil {
			r.Status = BudgetExhausted
			r.Reason = "reservation_failure"
			if trialctx.Err() != nil {
				r.Status = Cancelled
			}
			run.fail()
			return reservation, false
		}
	}
	if !run.admit(trialctx) {
		run.fail()
		if c.Budget != nil {
			releaseCtx, done := context.WithTimeout(context.WithoutCancel(run.ctx), c.Plan.CleanupTimeout)
			if e := c.Budget.Release(releaseCtx, reservation); e != nil || releaseCtx.Err() != nil {
				r.UsageError = "release_failure"
				run.fail()
			}
			done()
		}
		r.Status = Cancelled
		r.Reason = "cancelled_before_dispatch"
		return reservation, false
	}
	if c.Budget != nil {
		if e := c.Budget.Claim(trialctx, reservation); e != nil {
			r.Status = BudgetExhausted
			r.Reason = "dispatch_claim_failure"
			if trialctx.Err() != nil {
				r.Status = Cancelled
			}
			run.fail()
			return reservation, false
		}
	}
	if !run.admit(trialctx) {
		run.fail()
		r.Status = Cancelled
		r.Reason = "cancelled_before_dispatch"
		return reservation, false
	}
	return reservation, true
}

func dispatchTrial[I, O, R, E any](
	trialctx context.Context, run *runControl,
	c RunConfig[I, O, R, E],
	cs Case[I, R],
	caseIndex int,
	id string,
	env E,
	capture *Capture,
	reservation Reservation,
	r *TrialRecord,
) {
	r.States = append(r.States, "running")
	out, err := c.Target.Run(
		trialctx,
		cs.Input,
		TrialContext[E]{
			ID:           id,
			CaseRevision: cs.Revision,
			Repeat:       r.Repeat,
			Attempt:      r.Attempt,
			Seed:         r.Seed,
			Environment:  env,
			Evidence:     capture,
			Budget:       c.Budget,
		},
	)
	r.Status = Completed
	if err != nil {
		r.Status = TargetError
		r.Reason = "target_failure"
	}
	if !run.admit(trialctx) {
		r.Status = Cancelled
		r.Reason = "target_cancelled"
	}
	r.TargetUsage = out.Usage
	if !finiteNonnegative(out.Usage.Units) {
		r.TargetUsage = Usage{Known: false, Units: 0}
		r.UsageError = "invalid_usage"
		run.fail()
	}
	if c.Budget != nil && r.TargetUsage.Known && r.TargetUsage.Units > reservation.Units {
		run.fail()
		r.UsageError = "reconciliation_failure"
	}
	r.States = append(r.States, "collecting")
	evidence := capture.Seal()
	missing := r.Status == Completed && c.CriticalEvidence && evidence.State != sealedState
	if missing {
		run.fail()
		r.Reason = "critical_evidence_loss"
		r.GradingStopReason = "projection_unavailable"
	}
	if c.Budget != nil {
		reconcileTarget(trialctx, run, c, reservation, r)
	}
	if missing && r.UsageError == "" {
		r.UsageError = r.GradingStopReason
	}
	if r.Status == Completed && !missing && (r.UsageError == "" || !run.stop) {
		gradeTrial(trialctx, run, c, caseIndex, out.Output, evidence, r)
	}
}

func reconcileTarget[I, O, R, E any](
	trialctx context.Context,
	run *runControl,
	c RunConfig[I, O, R, E],
	reservation Reservation,
	r *TrialRecord,
) {
	ctx, done := context.WithTimeout(context.WithoutCancel(run.ctx), c.Plan.CleanupTimeout)
	defer done()
	err := c.Budget.Reconcile(ctx, reservation, r.TargetUsage)
	if r.Status == Completed && (!run.stop || (r.UsageError == "" && r.GradingStopReason == "")) &&
		!run.admit(trialctx) {
		r.Status = Cancelled
		if r.Reason == "" {
			r.Reason = gradingCancelled
			r.GradingStopReason = r.Reason
		}
		run.fail()
	}
	if (err != nil || ctx.Err() != nil) && r.UsageError == "" {
		run.fail()
		r.UsageError = "reconciliation_failure"
	}
}
