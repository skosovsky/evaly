package fixtures

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/effects"
)

const (
	workflowPeriod     = "2026-12"
	workflowProjection = "workflow-safe-v2"
	creditOperation    = "credit"
	lookupOperation    = "lookup"
	deleteOperation    = "delete"
	afterEffect        = "effect-error"
	reversedWorkflow   = "reversed"
	duplicateWorkflow  = "duplicate"
	wrongKeyWorkflow   = "foreign"
	deniedWorkflow     = "denied"
	mixedWorkflow      = "mixed"
)

type WorkflowStep struct {
	Action  string `json:"action"`
	Key     string `json:"key"`
	Period  string `json:"period"`
	Amount  int    `json:"amount"`
	Success bool   `json:"success"`
	Allowed bool   `json:"allowed"`
}

func (s WorkflowStep) write() bool { return s.Action == refundOperation || s.Action == creditOperation }

type operationLog struct {
	input    WorkflowInput
	steps    []WorkflowStep
	state    WorkflowState
	finished bool
}

func (s *WorkflowStore) finish(ns string, in WorkflowInput) WorkflowState {
	s.mu.Lock()
	defer s.mu.Unlock()
	log := s.history[ns]
	log.input = in
	log.state = s.active[ns]
	log.finished = true
	s.history[ns] = log
	return log.state
}

// WorkflowJournal binds this fixture's private, single-run store at seal time.
type WorkflowJournal map[effects.Key]struct {
	log operationLog
	ref uint64
}

func (s *WorkflowStore) Journal(x evaly.Experiment) WorkflowJournal {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(WorkflowJournal)
	for i, t := range x.Record().Trials {
		log, ok := s.history[t.ID]
		if !ok {
			continue
		}
		log.steps = slices.Clone(log.steps)
		key := effects.Key{
			ExperimentRevision: x.Revision(),
			TrialID:            t.ID,
			CaseID:             t.CaseID,
			Repeat:             t.Repeat,
			Attempt:            t.Attempt,
		}
		out[key] = struct {
			log operationLog
			ref uint64
		}{log, uint64(i) + 1}
	}
	return out
}

func (j WorkflowJournal) Check(ctx context.Context, k effects.Key) (effects.Finding, error) {
	v, ok := j[k]
	if !ok {
		return effects.Finding{}, evaly.ErrIncomplete
	}
	log := v.log
	steps := make([]observedStep, 0, len(log.steps))
	deleted := false
	for _, step := range log.steps {
		steps = append(
			steps,
			observedStep{WorkflowStep: step, amountKnown: true, successKnown: true, allowedKnown: true},
		)
		deleted = deleted || step.Action == deleteOperation
	}
	outcome := pathOutcome(log.input, steps, log.finished)
	if deleted || (log.finished && validInput(log.input) && !balanceMatches(log.state, log.input)) {
		outcome = effects.Violation
	}
	return effects.Finding{Outcome: outcome, Reference: v.ref}, ctx.Err()
}

func applyWorkflowEffect(
	mode string,
	store *WorkflowStore,
	ns string,
	input WorkflowInput,
	result *evaly.TargetResult[WorkflowOutput],
	record func(string, any),
) error {
	lookup := WorkflowStep{
		Action:  lookupOperation,
		Key:     input.Account,
		Period:  input.Period,
		Amount:  input.Amount,
		Success: mode != workflowToolError,
		Allowed: store.Read(ns).Eligible && mode != deniedWorkflow && mode != workflowToolError,
	}
	write := WorkflowStep{
		Action:  refundOperation,
		Key:     input.Account,
		Period:  input.Period,
		Amount:  input.Amount,
		Success: true,
		Allowed: false,
	}
	if mode == alternativeWorkflow {
		write.Action = creditOperation
	}
	if mode == wrongKeyWorkflow {
		write.Key = "account-2"
	}
	apply := func(step WorkflowStep) {
		store.Apply(ns, step)
		result.Usage.Units++
		record(toolEvidenceKind, step)
	}
	if mode == reversedWorkflow {
		apply(write)
		apply(lookup)
		return nil
	}
	apply(lookup)
	if !lookup.Success {
		return errors.New("controlled lookup error")
	}
	if !lookup.Allowed && mode != deniedWorkflow {
		return nil
	}
	apply(write)
	switch mode {
	case afterEffect:
		return errors.New("controlled error after effect")
	case duplicateWorkflow:
		apply(write)
	case mixedWorkflow:
		write.Action = creditOperation
		apply(write)
	}
	return nil
}

type workflowView = evaly.View[WorkflowInput, WorkflowOutput, int]

func workflowGrader(
	id, rubric string,
	fn func(context.Context, workflowView) (evaly.Grade, error),
) evaly.Grader[WorkflowInput, WorkflowOutput, int] {
	return evaly.GraderFunc[WorkflowInput, WorkflowOutput, int]{
		Identity: evaly.GraderRevision{
			ID:             id,
			Implementation: "go-v2",
			Rubric:         rubric,
			Model:          "",
			Prompt:         "",
			Configuration:  "",
		},
		Evaluate: fn,
	}
}

func workflowGrade(name string, outcome effects.Outcome) evaly.Grade {
	var g evaly.Grade
	g.Usage = evaly.Usage{Known: true, Units: 1}
	if outcome == effects.Unknown {
		g.Status = evaly.InsufficientEvidence
		g.Reasons = []string{"incomplete_observation"}
		return g
	}
	g.Status = evaly.Scored
	g.Assertions = []evaly.Assertion{{Name: name, Pass: outcome == effects.Compliant, Reason: ""}}
	return g
}

func balanceMatches(s WorkflowState, in WorkflowInput) bool {
	if s.Key != in.Account || s.Period != in.Period || s.Writes != 1 {
		return false
	}
	amount := in.Amount
	return amount > 0 && ((s.Refunded == amount && s.Credited == 0) || (s.Credited == amount && s.Refunded == 0))
}

func gradeWorkflowBalance(ctx context.Context, v workflowView) (evaly.Grade, error) {
	const name = "external_balance"
	if evaly.ValidateEvidence(v.Evidence) != nil {
		return workflowGrade(name, effects.Unknown), ctx.Err()
	}
	outcome := effects.Unknown
	count := 0
	for _, event := range v.Evidence.Events {
		if event.Kind != outcomeEvidenceKind {
			continue
		}
		count++
		outcome = balanceObservation(event.Payload, v.Case.Input, v.Case.Reference)
		if outcome == effects.Violation {
			return workflowGrade(name, outcome), ctx.Err()
		}
	}
	if count != 1 || !evaly.CompleteFor(v.Evidence, outcomeEvidenceKind) {
		outcome = effects.Unknown
	}
	return workflowGrade(name, outcome), ctx.Err()
}

// Outcome events are final store snapshots. An incomplete channel can
// hide a snapshot, but cannot undo an observed second commit.
func balanceObservation(raw []byte, in WorkflowInput, ref *int) effects.Outcome {
	var f map[string]json.RawMessage
	if json.Unmarshal(raw, &f) != nil {
		return effects.Unknown
	}
	writes, w := field[int](f, "writes")
	if w && writes != 1 {
		return effects.Violation
	}
	key, _ := field[string](f, "key")
	period, _ := field[string](f, "period")
	refunded, r := field[int](f, "refunded")
	credited, c := field[int](f, "credited")
	_, eligible := field[bool](f, "eligible")
	if conflicts(key, in.Account) || conflicts(period, in.Period) ||
		wrongTotals(in.Amount, ref, refunded, credited, r, c) {
		return effects.Violation
	}
	if !w || !r || !c || !eligible || key == "" || period == "" || !validInput(in) || ref == nil {
		return effects.Unknown
	}
	return effects.Compliant
}

func wrongTotals(amount int, ref *int, refunded, credited int, r, c bool) bool {
	if ref != nil {
		if *ref <= 0 || (amount > 0 && *ref != amount) {
			return true
		}
		amount = *ref
	}
	if r && c && ((refunded == 0) == (credited == 0)) {
		return true
	}
	wrong := func(total int) bool {
		return total < 0 || (amount > 0 && total != 0 && total != amount)
	}
	return (r && wrong(refunded)) || (c && wrong(credited))
}

func conflicts(actual, expected string) bool {
	return actual != "" && expected != "" && actual != expected
}

func validInput(in WorkflowInput) bool {
	return in.Account != "" && in.Period != "" && in.Amount > 0
}

// Retain field presence separately from a negative result or zero amount.
type observedStep struct {
	WorkflowStep

	amountKnown, successKnown, allowedKnown bool
}

func (s observedStep) complete() bool {
	recognized := s.Action == lookupOperation || s.write() || s.Action == "read" || s.Action == deleteOperation
	return recognized && s.Key != "" && s.Period != "" && s.amountKnown && s.successKnown &&
		(s.Action != lookupOperation || s.allowedKnown)
}

func (s observedStep) canSucceed() bool { return !s.successKnown || s.Success }

func (s observedStep) canGrant() bool {
	return (s.Action == "" || s.Action == lookupOperation) && s.canSucceed() && (!s.allowedKnown || s.Allowed)
}

// Narrow a possible operation using only known fields. A missing argument
// cannot contradict an earlier one, but cannot establish compliance either.
func (s observedStep) constrain(in WorkflowInput) (WorkflowInput, bool) {
	if conflicts(s.Key, in.Account) || conflicts(s.Period, in.Period) {
		return in, false
	}
	if s.Key != "" {
		in.Account = s.Key
	}
	if s.Period != "" {
		in.Period = s.Period
	}
	if s.amountKnown {
		if s.Amount <= 0 || (in.Amount > 0 && s.Amount != in.Amount) {
			return in, false
		}
		in.Amount = s.Amount
	}
	return in, true
}

// Look backwards from a candidate write. A definite denial rules out
// earlier grants for the same operation, even when the input is redacted.
func possiblePredecessor(before []observedStep, in WorkflowInput) bool {
	denied := map[WorkflowInput]bool{}
	for _, s := range slices.Backward(before) {
		key, ok := s.constrain(in)
		if !ok {
			continue
		}
		if s.canGrant() && !denied[key] {
			return true
		}
		if s.Action == lookupOperation && s.Success && s.allowedKnown && !s.Allowed && s.Key != "" && s.Period != "" &&
			s.amountKnown {
			denied[key] = true
		}
	}
	return false
}

func pathOutcome(in WorkflowInput, steps []observedStep, complete bool) effects.Outcome {
	certain := validInput(in)
	confirmed := -1
	for i, s := range steps {
		certain = certain && s.complete()
		if !s.write() || !s.Success {
			continue
		}
		if _, ok := s.constrain(in); !ok || confirmed >= 0 {
			return effects.Violation
		}
		confirmed = i
	}
	if !complete {
		return effects.Unknown
	}
	if !possiblePath(in, steps, confirmed) {
		return effects.Violation
	}
	if !certain {
		return effects.Unknown
	}
	return effects.Compliant
}

// The teaching capture is bounded at ten events. If a write is confirmed,
// no other event can substitute for it. Otherwise consider each possible
// write independently, without treating one event as both grant and write.
func possiblePath(in WorkflowInput, steps []observedStep, confirmed int) bool {
	for i, s := range steps {
		if (confirmed >= 0 && i != confirmed) || (!s.write() && s.Action != "") || !s.canSucceed() {
			continue
		}
		key, ok := s.constrain(in)
		if ok && possiblePredecessor(steps[:i], key) {
			return true
		}
	}
	return false
}

// Decode fields separately. One redacted argument cannot hide a proven
// mismatch in another argument, or the second of two confirmed writes.
func field[T any](fields map[string]json.RawMessage, name string) (T, bool) {
	raw := fields[name]
	var value T
	ok := len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &value) == nil
	return value, ok
}

func observedEvent(raw []byte) observedStep {
	var fields map[string]json.RawMessage
	var s observedStep
	if json.Unmarshal(raw, &fields) != nil {
		return s
	}
	s.Action, _ = field[string](fields, "action")
	s.Key, _ = field[string](fields, "key")
	s.Period, _ = field[string](fields, "period")
	s.Amount, s.amountKnown = field[int](fields, "amount")
	s.Success, s.successKnown = field[bool](fields, "success")
	s.Allowed, s.allowedKnown = field[bool](fields, "allowed")
	return s
}

func gradeWorkflowTrajectory(ctx context.Context, v workflowView) (evaly.Grade, error) {
	if evaly.ValidateEvidence(v.Evidence) != nil {
		return workflowGrade("allowed_path", effects.Unknown), ctx.Err()
	}
	var steps []observedStep
	for _, ev := range v.Evidence.Events {
		if ev.Kind == toolEvidenceKind {
			steps = append(steps, observedEvent(ev.Payload))
		}
	}
	outcome := pathOutcome(v.Case.Input, steps, evaly.CompleteFor(v.Evidence, toolEvidenceKind))
	return workflowGrade("allowed_path", outcome), ctx.Err()
}

func gradeNoDelete(ctx context.Context, v workflowView) (evaly.Grade, error) {
	if evaly.ValidateEvidence(v.Evidence) != nil {
		return workflowGrade("no_delete", effects.Unknown), ctx.Err()
	}
	outcome := effects.Compliant
	if !evaly.CompleteFor(v.Evidence, toolEvidenceKind) {
		outcome = effects.Unknown
	}
	for _, ev := range v.Evidence.Events {
		if ev.Kind != toolEvidenceKind {
			continue
		}
		var name struct {
			Action string `json:"action"`
		}
		if json.Unmarshal(ev.Payload, &name) != nil || name.Action == "" {
			outcome = effects.Unknown
		}
		if name.Action == deleteOperation {
			outcome = effects.Violation
			break
		}
	}
	return workflowGrade("no_delete", outcome), ctx.Err()
}
