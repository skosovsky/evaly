package main

import (
	"context"
	"sync"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/effects"
)

// One fresh journal per side, written during execution, read only after sealing.
type journal[T any] struct {
	mu      sync.Mutex
	entries map[string]entry[T]
}

type entry[T any] struct {
	value T
	ref   uint64
}

func (j *journal[T]) save(id string, v T) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.entries == nil {
		j.entries = make(map[string]entry[T])
	}
	j.entries[id] = entry[T]{value: v, ref: uint64(len(j.entries)) + 1}
}

// Bind once at the point where the paired execution returns its revisions.
// The journal stays private. A reused trial ID in another run cannot select it.
func (j *journal[T]) bind(x evaly.Experiment) observations[T] {
	snapshots := make(map[effects.Key]entry[T])
	for _, tr := range x.Record().Trials {
		if v, ok := j.entries[tr.ID]; ok {
			snapshots[effects.Key{ExperimentRevision: x.Revision(), TrialID: tr.ID, CaseID: tr.CaseID, Repeat: tr.Repeat, Attempt: tr.Attempt}] = v
		}
	}
	return snapshots
}

type observations[T any] map[effects.Key]entry[T]

func (snapshots observations[T]) reader(decide func(T) effects.Outcome) effects.Check {
	return func(ctx context.Context, key effects.Key) (effects.Finding, error) {
		if err := ctx.Err(); err != nil {
			return effects.Finding{}, err
		}
		item, ok := snapshots[key]
		if !ok {
			return effects.Finding{}, evaly.ErrIncomplete
		}
		return effects.Finding{Outcome: decide(item.value), Reference: item.ref}, nil
	}
}

type delivery struct {
	inputs, sent, leads int
	terminal            bool
}

func checkBot(d delivery) effects.Outcome {
	if d.sent > 1 || d.leads > 1 {
		return effects.Violation
	}
	if !d.terminal {
		return effects.Unknown
	}
	if d.sent != 1 || d.leads != 1 {
		return effects.Violation
	}
	return effects.Compliant
}

type change struct {
	before, after, amount int
	terminal, reversed    bool
}

func checkBalance(c change) effects.Outcome {
	if !c.terminal {
		return effects.Unknown
	}
	if c.after-c.before != c.amount {
		return effects.Violation
	}
	return effects.Compliant
}
