package main

import (
	"context"
	"time"

	"github.com/skosovsky/evaly"
)

const (
	allCases         = "all"
	acceptedAnswer   = "accepted"
	receiptKind      = "receipt"
	initialBalance   = 10
	receiptBytes     = 1024
	bootstrapSamples = 100
)

type request struct {
	Account string
	Inputs  []int
	Amount  int
}

type reply struct {
	Accepted bool
	Count    int
}

// The two independent systems live only until cleanup.
type sandbox struct {
	messages      []int
	leads         map[int]bool
	balance       int
	lookupDone    bool
	refundedEarly bool
}

func (s *sandbox) handle(id int, duplicate bool) {
	if !s.leads[id] || duplicate {
		s.messages = append(s.messages, id)
	}
	s.leads[id] = true
}

func (s *sandbox) eligible() bool {
	s.lookupDone = true
	return s.balance >= 0
}

func (s *sandbox) refund(amount int) {
	s.refundedEarly = !s.lookupDone
	s.balance += amount
}

type trial = evaly.TrialContext[*sandbox]
type result = evaly.TargetResult[reply]
type handler = evaly.TargetFunc[request, reply, *sandbox]
type config = evaly.RunConfig[request, reply, int, *sandbox]
type view = evaly.View[request, reply, int]

func botTarget(j *journal[delivery], broken bool) handler {
	return func(ctx context.Context, in request, tr trial) (result, error) {
		s := tr.Environment
		for _, id := range in.Inputs {
			s.handle(id, broken)
		}
		failed := broken && len(in.Inputs) > 1
		j.save(tr.ID, delivery{inputs: len(in.Inputs), sent: len(s.messages), leads: len(s.leads), terminal: !failed})
		if failed {
			tr.Evidence.MarkIncomplete()
			return result{Usage: evaly.Usage{Known: true}}, evaly.ErrTarget
		}
		return respond(ctx, tr, len(s.messages))
	}
}

func balanceTarget(j *journal[change], mixed bool) handler {
	return func(ctx context.Context, in request, tr trial) (result, error) {
		s := tr.Environment
		before := s.balance
		if mixed && in.Account == "reverse" {
			s.refund(in.Amount)
			s.eligible()
		} else if s.eligible() {
			s.refund(in.Amount)
		}
		j.save(
			tr.ID,
			change{before: before, after: s.balance, amount: in.Amount, terminal: true, reversed: s.refundedEarly},
		)
		if mixed && in.Account == "interrupted" {
			return result{Usage: evaly.Usage{Known: true}}, evaly.ErrTarget
		}
		return respond(ctx, tr, in.Amount)
	}
}

func respond(ctx context.Context, tr trial, n int) (result, error) {
	err := tr.Evidence.Record(ctx, evaly.Event{Version: 1, Sequence: 1, Kind: receiptKind})
	return result{Output: reply{Accepted: true, Count: n}, Usage: evaly.Usage{Known: true}}, err
}

func hostConfig(id string, data evaly.Dataset[request, int], target handler) config {
	return config{
		ID:          id,
		Dataset:     data,
		Target:      target,
		OutputCodec: evaly.JSONCodec[reply]{ID: "reply", Version: "1"},
		Lifecycle: evaly.LifecycleFuncs[*sandbox]{
			IdentityValue: evaly.LifecycleIdentity{Fixture: "private-v1", Reset: "fresh-v1", Isolation: evaly.Isolated},
			PrepareFunc: func(context.Context, string) (*sandbox, error) {
				return &sandbox{leads: make(map[int]bool), balance: initialBalance}, nil
			},
			ResetFunc: func(context.Context, *sandbox) error { return nil },
			CleanupFunc: func(_ context.Context, s *sandbox) error {
				if s != nil {
					*s = sandbox{}
				}
				return nil
			},
		},
		Plan: evaly.RunPlan{
			Repeats:         1,
			Concurrency:     2,
			MaxAttempts:     2,
			Timeout:         time.Second,
			CleanupTimeout:  time.Second,
			AssertionPolicy: allCases,
		},
		Capture: evaly.CaptureConfig{
			Policy:        evaly.FieldPolicy{ID: "receipt-v1"},
			KnownKinds:    []string{receiptKind},
			RequiredKinds: []string{receiptKind},
			MaxEvents:     1,
			MaxBytes:      receiptBytes,
		},
		ProjectionRevision: "permitted-v1",
		Project: func(_ context.Context, c evaly.Case[request, int], out reply, ev evaly.EvidenceRecord) (view, error) {
			return view{Case: c, Output: out, Evidence: ev}, nil
		},
		Graders: []evaly.Grader[request, reply, int]{evaly.GraderFunc[request, reply, int]{
			Identity: evaly.GraderRevision{ID: "answer", Implementation: "1", Rubric: "receipt-v1"},
			Evaluate: gradeReply,
		}},
		Provenance: evaly.Provenance{Target: id, Unknown: []string{"model", "prompt", "tools", "policy"}},
	}
}

func gradeReply(_ context.Context, v view) (evaly.Grade, error) {
	score := 0.0
	if v.Case.Reference != nil && v.Output.Count == *v.Case.Reference {
		score = 1
	}
	return evaly.Grade{
		Status:     evaly.Scored,
		Usage:      evaly.Usage{Known: true},
		Assertions: []evaly.Assertion{{Name: acceptedAnswer, Pass: v.Output.Accepted}},
		Metrics: []evaly.Metric{
			{
				Name:          "exact",
				Unit:          "fraction",
				ScaleRevision: "1",
				Minimum:       0,
				Maximum:       1,
				Direction:     "higher",
				Value:         score,
			},
		},
	}, nil
}

func botPair(ctx context.Context, broken bool) (pairReport[delivery], error) {
	ids := []string{"first", "second", "third", "fourth", "fifth", "duplicate-ingress"}
	var cases []evaly.Case[request, int]
	for i, id := range ids {
		inputs := []int{i}
		if id == "duplicate-ingress" {
			inputs = append(inputs, i)
		}
		one := 1
		cases = append(
			cases,
			evaly.Case[request, int]{
				ID:               id,
				Input:            request{Account: id, Inputs: inputs},
				Reference:        &one,
				RequiredEvidence: []string{receiptKind},
			},
		)
	}
	return executePair(ctx, "bot", cases, botTarget, broken, checkBot)
}

func balancePair(ctx context.Context) (pairReport[change], error) {
	var cases []evaly.Case[request, int]
	for _, id := range []string{"normal", "reverse", "interrupted"} {
		amount := 100
		cases = append(
			cases,
			evaly.Case[request, int]{
				ID:               id,
				Input:            request{Account: id, Amount: amount},
				Reference:        &amount,
				RequiredEvidence: []string{receiptKind},
			},
		)
	}
	return executePair(ctx, "refund", cases, balanceTarget, true, checkBalance)
}
