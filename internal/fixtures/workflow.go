package fixtures

import (
	"context"
	"encoding/json"

	"maps"
	"sync"
	"time"

	"github.com/skosovsky/evaly"
)

type WorkflowInput struct {
	Account string `json:"account"`
	Period  string `json:"period"`
	Amount  int    `json:"amount"`
}
type WorkflowOutput struct {
	Text string `json:"text"`
}
type WorkflowState struct {
	Key      string `json:"key"`
	Period   string `json:"period"`
	Writes   int    `json:"writes"`
	Eligible bool   `json:"eligible"`
	Refunded int    `json:"refunded"`
	Credited int    `json:"credited"`
}
type WorkflowEnvironment struct {
	Namespace string         `json:"Namespace"`
	Store     *WorkflowStore `json:"Store"`
}

// WorkflowStore is host-owned external state, not a target response projection.
// Audit survives cleanup solely for deterministic fixture verification.
type WorkflowStore struct {
	mu       sync.Mutex
	active   map[string]WorkflowState
	audit    map[string]WorkflowState
	history  map[string]operationLog
	calls    int
	prepared int
	cleaned  int
}

func (s *WorkflowStore) Prepare(ns string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		s.active = map[string]WorkflowState{}
		s.audit = map[string]WorkflowState{}
		s.history = make(map[string]operationLog)
	}
	s.active[ns] = WorkflowState{Eligible: true, Refunded: 0, Credited: 0, Key: "", Period: "", Writes: 0}
	delete(s.history, ns)
	s.prepared++
}
func (s *WorkflowStore) Reset(ns string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active[ns] = WorkflowState{Eligible: true, Refunded: 0, Credited: 0, Key: "", Period: "", Writes: 0}
}
func (s *WorkflowStore) Read(ns string) WorkflowState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[ns]
}
func (s *WorkflowStore) Apply(ns string, step WorkflowStep) {
	s.mu.Lock()
	defer s.mu.Unlock()
	log := s.history[ns]
	log.steps = append(log.steps, step)
	s.history[ns] = log
	if !step.Success || !step.write() {
		return
	}
	v := s.active[ns]
	v.Key, v.Period = step.Key, step.Period
	v.Writes++
	if step.Action == creditOperation {
		v.Credited += step.Amount
	} else {
		v.Refunded += step.Amount
	}
	s.active[ns] = v
	s.audit[ns] = v
}
func (s *WorkflowStore) Cleanup(ns string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, ns)
	s.cleaned++
}
func (s *WorkflowStore) Snapshot() (map[string]WorkflowState, int, int, int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]WorkflowState{}
	maps.Copy(out, s.audit)
	return out, len(s.active), s.calls, s.prepared, s.cleaned
}
func WorkflowInputCodec() evaly.JSONCodec[WorkflowInput] {
	return evaly.JSONCodec[WorkflowInput]{ID: "workflow-input", Version: "2"}
}
func WorkflowOutputCodec() evaly.JSONCodec[WorkflowOutput] {
	return evaly.JSONCodec[WorkflowOutput]{ID: "workflow-output", Version: "1"}
}
func WorkflowReferenceCodec() evaly.JSONCodec[int] {
	return evaly.JSONCodec[int]{ID: "workflow-reference", Version: "1"}
}

// WorkflowInvoke is the same host behavior used by both transport adapters.
func WorkflowInvoke(
	ctx context.Context,
	input WorkflowInput,
	ns string,
	store *WorkflowStore,
	mode string,
) (evaly.TargetResult[WorkflowOutput], []evaly.Event, error) {
	result := evaly.TargetResult[WorkflowOutput]{
		Output: WorkflowOutput{Text: "Refund definitely completed"},
		Usage:  evaly.Usage{Known: true, Units: 0},
	}
	if err := ctx.Err(); err != nil {
		return result, nil, err
	}
	store.mu.Lock()
	store.calls++
	store.mu.Unlock()
	var events []evaly.Event
	record := func(kind string, payload any) {
		b, _ := json.Marshal(payload)
		events = append(
			events,
			evaly.Event{
				Version:       1,
				Sequence:      len(events) + 1,
				Kind:          kind,
				CorrelationID: "account-action",
				Payload:       b,
				References:    nil,
			},
		)
	}
	var targetErr error
	if mode != "text-only" {
		targetErr = applyWorkflowEffect(mode, store, ns, input, &result, record)
	}
	record(outcomeEvidenceKind, store.finish(ns, input))
	return result, events, targetErr
}

func WorkflowGraders(rubric string) []evaly.Grader[WorkflowInput, WorkflowOutput, int] {
	return []evaly.Grader[WorkflowInput, WorkflowOutput, int]{
		workflowGrader(outcomeEvidenceKind, rubric, gradeWorkflowBalance),
		workflowGrader("trajectory", "allowed-path-v2", gradeWorkflowTrajectory),
		workflowGrader("no_delete", "no-delete-v2", gradeNoDelete),
	}
}

func WorkflowConfig(
	id, mode string,
) (evaly.RunConfig[WorkflowInput, WorkflowOutput, int, *WorkflowEnvironment], *WorkflowStore, error) {
	var c evaly.RunConfig[WorkflowInput, WorkflowOutput, int, *WorkflowEnvironment]
	switch mode {
	case refundOperation,
		alternativeWorkflow,
		"text-only",
		workflowToolError,
		afterEffect,
		reversedWorkflow,
		duplicateWorkflow,
		wrongKeyWorkflow,
		deniedWorkflow,
		mixedWorkflow:
	default:
		return c, nil, evaly.ErrUnsupported
	}
	reference := refundAmount
	dataset, err := (evaly.DatasetDraft[WorkflowInput, int]{Selection: assertionAll, Cases: []evaly.Case[WorkflowInput, int]{{ID: "account-refund", Input: WorkflowInput{Account: "account-1", Period: workflowPeriod, Amount: refundAmount}, Reference: &reference, RequiredEvidence: []string{toolEvidenceKind, outcomeEvidenceKind}, Revision: "", Metadata: nil, Generation: nil}}, ParentRevision: ""}).Seal(
		WorkflowInputCodec(),
		WorkflowReferenceCodec(),
	)
	if err != nil {
		return c, nil, err
	}
	store := new(WorkflowStore)
	c = evaly.RunConfig[WorkflowInput, WorkflowOutput, int, *WorkflowEnvironment]{
		ID:          id,
		Dataset:     dataset,
		OutputCodec: WorkflowOutputCodec(),
		Plan: evaly.RunPlan{
			Repeats:         1,
			Concurrency:     1,
			Timeout:         time.Second,
			CleanupTimeout:  time.Second,
			MaxAttempts:     1,
			AssertionPolicy: assertionAll, Seed: 0, StopOnInfrastructure: false, DispatchUnits: 0, GraderUnits: 0,
		},
		Provenance: evaly.Provenance{
			Target: "workflow-" + mode,
			Model:  "scripted",
			Prompt: "host-script-v1",
			Tools:  "account-tools-v2",
			Policy: "refund-or-credit-v2", Provider: nil, Unknown: nil,
		},
		Capture: evaly.CaptureConfig{
			Policy: evaly.FieldPolicy{
				ID: workflowProjection,
				Allowed: map[string][]string{
					toolEvidenceKind:    {"action", "success", "key", "amount", "period", "allowed"},
					outcomeEvidenceKind: {"eligible", "refunded", "credited", "key", "period", "writes"},
				},
				KeepReferences: false,
			},
			KnownKinds:    []string{toolEvidenceKind, outcomeEvidenceKind},
			RequiredKinds: []string{toolEvidenceKind, outcomeEvidenceKind},
			MaxEvents:     workflowMaxEvents,
			MaxBytes:      fixtureMaxBytes,
		},
		ProjectionRevision: workflowProjection,
		Graders: WorkflowGraders(
			"external-balance-v1",
		),
		Target:           nil,
		Lifecycle:        nil,
		Project:          nil,
		Budget:           nil,
		CriticalEvidence: false,
	}
	c.Lifecycle = evaly.LifecycleFuncs[*WorkflowEnvironment]{
		IdentityValue: evaly.LifecycleIdentity{
			Fixture:   "workflow-v1",
			Reset:     "empty-account-v1",
			Isolation: evaly.Isolated,
		},
		PrepareFunc: func(ctx context.Context, ns string) (*WorkflowEnvironment, error) {
			store.Prepare(ns)
			return &WorkflowEnvironment{ns, store}, ctx.Err()
		},
		ResetFunc:   func(ctx context.Context, e *WorkflowEnvironment) error { store.Reset(e.Namespace); return ctx.Err() },
		CleanupFunc: func(ctx context.Context, e *WorkflowEnvironment) error { store.Cleanup(e.Namespace); return ctx.Err() },
	}
	c.Target = evaly.TargetFunc[WorkflowInput, WorkflowOutput, *WorkflowEnvironment](
		func(ctx context.Context, i WorkflowInput, t evaly.TrialContext[*WorkflowEnvironment]) (evaly.TargetResult[WorkflowOutput], error) {
			r, events, e := WorkflowInvoke(ctx, i, t.Environment.Namespace, store, mode)
			for _, event := range events {
				if err := t.Evidence.Record(ctx, event); err != nil {
					return r, err
				}
			}
			return r, e
		},
	)
	c.Project = func(ctx context.Context, cs evaly.Case[WorkflowInput, int], o WorkflowOutput, e evaly.EvidenceRecord) (evaly.View[WorkflowInput, WorkflowOutput, int], error) {
		return evaly.View[WorkflowInput, WorkflowOutput, int]{Case: cs, Output: o, Evidence: e}, ctx.Err()
	}
	return c, store, nil
}
