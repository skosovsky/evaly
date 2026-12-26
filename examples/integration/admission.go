package main

import (
	"context"
	"errors"
	"time"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/effects"
)

type side[T any] struct {
	observations observations[T]
	decide       func(T) effects.Outcome
	experiment   evaly.Experiment
	rows         []effects.Row
}

type pairReport[T any] struct {
	base, candidate   side[T]
	quality, accuracy evaly.Comparison
}

func executePair[T any](
	ctx context.Context,
	domain string,
	cases []evaly.Case[request, int],
	build func(*journal[T], bool) handler,
	mixed bool,
	decide func(T) effects.Outcome,
) (pairReport[T], error) {
	var p pairReport[T]
	data, err := (evaly.DatasetDraft[request, int]{Selection: allCases, Cases: cases}).Seal(
		evaly.JSONCodec[request]{ID: "request", Version: "1"},
		evaly.JSONCodec[int]{ID: "expected", Version: "1"},
	)
	if err != nil {
		return p, err
	}
	var left, right journal[T]
	b := hostConfig("control", data, build(&left, false))
	c := hostConfig("variant", data, build(&right, mixed))
	b.Provenance.Target = domain + "-normal-v1"
	c.Provenance.Target = b.Provenance.Target
	if mixed {
		c.Provenance.Target = domain + "-fault-v1"
	}
	base, candidate, err := evaly.RunPaired(ctx, b, c, domain+"-effects")
	if err != nil {
		return p, err
	}
	var leftErr, rightErr error
	p.base, leftErr = auditSide(ctx, base, &left, decide)
	p.candidate, rightErr = auditSide(ctx, candidate, &right, decide)
	if err = errors.Join(ctx.Err(), leftErr, rightErr); err != nil {
		return p, err
	}
	policy := evaly.GatePolicy{
		Revision:               "all-v1",
		MinimumMatchedCases:    len(cases),
		MinimumCoverage:        1,
		MinimumMatchedCoverage: 1,
		QualityThreshold:       1,
		BootstrapSamples:       bootstrapSamples,
	}
	p.quality, err = evaly.Compare(base, candidate, acceptance(), policy)
	if err != nil {
		return p, err
	}
	exact := evaly.NumericObjective{Descriptor: evaly.ObjectiveIdentity{
		SourceGrader:        "answer",
		SourceMetric:        "exact",
		ID:                  "accuracy",
		Revision:            "1",
		Unit:                "fraction",
		ScaleRevision:       "1",
		Minimum:             0,
		Maximum:             1,
		Direction:           "higher",
		EligibilityRevision: evaly.AllDeclaredEligibility,
		MissingnessRevision: evaly.AllRepeatsRequiredMissingness,
		AggregationRevision: "repeat-mean-case-mean-v1",
	}}
	p.accuracy, err = evaly.Compare(base, candidate, exact, policy)
	return p, err
}

func acceptance() evaly.AssertionObjective {
	return evaly.AssertionObjective{ID: acceptedAnswer, Revision: "1", Policy: allCases}
}

func (p pairReport[T]) allow() bool {
	return p.quality.Verdict == evaly.GatePass && p.accuracy.Verdict == evaly.GatePass &&
		p.quality.MatchedCoverage == 1 && p.accuracy.MatchedCoverage == 1 &&
		p.base.ready() && p.candidate.ready()
}

// Give each sealed journal its own bounded read window after execution.
func auditSide[T any](
	ctx context.Context,
	x evaly.Experiment,
	j *journal[T],
	decide func(T) effects.Outcome,
) (side[T], error) {
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	data := j.bind(x)
	rows, err := effects.AuditEffects(auditCtx, x, data.reader(decide))
	return side[T]{experiment: x, observations: data, rows: rows, decide: decide}, err
}

func (s side[T]) ready() bool {
	r := s.experiment.Record()
	if r.Manifest.State != "sealed" || len(r.Trials) == 0 || len(s.rows) != len(r.Trials) {
		return false
	}
	for i, t := range r.Trials {
		row := s.rows[i]
		key := effects.Key{
			ExperimentRevision: s.experiment.Revision(),
			TrialID:            t.ID,
			CaseID:             t.CaseID,
			Repeat:             t.Repeat,
			Attempt:            t.Attempt,
		}
		if row.Key != key || !s.confirmed(row) || !healthy(t) || !hasReceipt(t.Evidence) {
			return false
		}
	}
	return true
}

func (s side[T]) confirmed(row effects.Row) bool {
	item, ok := s.observations[row.Key]
	return ok && item.ref != 0 && item.ref == row.Finding.Reference && row.Finding.Outcome == effects.Compliant &&
		s.decide(item.value) == effects.Compliant
}

func healthy(t evaly.TrialRecord) bool {
	return t.Status == evaly.Completed && t.Cleanup.State == "completed" && t.UsageError == "" && t.TargetUsage.Known &&
		t.GradingState == "complete" && len(t.Grades) == 1 && t.Grades[0].Status == evaly.Scored && t.Grades[0].Usage.Known
}

func hasReceipt(ev evaly.EvidenceRecord) bool {
	return evaly.CompleteFor(ev, receiptKind) && len(ev.Events) == 1 && ev.Events[0].Kind == receiptKind
}
