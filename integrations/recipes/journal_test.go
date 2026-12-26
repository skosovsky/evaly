package recipes_test

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/skosovsky/prompty"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/integrations/recipes"
)

func TestComponentLiability(t *testing.T) {
	for _, tc := range []struct {
		u    prompty.Usage
		want float64
	}{
		{prompty.Usage{PromptTokens: 2, Known: []prompty.UsageCounter{prompty.UsagePrompt}}, 10},
		{prompty.Usage{Known: []prompty.UsageCounter{prompty.UsagePrompt, prompty.UsageCompletion}}, 0},
		{prompty.Usage{PromptTokens: 2, CompletionTokens: 3, PromptTokensCached: 1, CompletionTokensReasoning: 1, Known: []prompty.UsageCounter{prompty.UsagePrompt, prompty.UsageCompletion, prompty.UsageCacheRead, prompty.UsageReasoning}}, 5},
	} {
		// Arrange.
		c := recipes.Conversion{
			Identity:   "components-v1",
			Mode:       "components",
			SourceUnit: "token",
			Unit:       "credit",
			InputRate:  1,
			OutputRate: 1,
			Bound:      10,
		}
		b, err := evaly.NewMemoryBudget(10)
		check(t, err)
		r, err := b.Reserve(t.Context(), "call", 10)
		check(t, err)
		check(t, b.Claim(t.Context(), r))
		// Act.
		u, err := c.Convert("token", tc.u)
		check(t, err)
		check(t, b.Reconcile(t.Context(), r, u))
		// Assert.
		if b.Used() != tc.want || u.Known != (tc.want != 10) {
			t.Fatal(u, b.Used())
		}
	}
}

func TestJournalRepeats(t *testing.T) {
	// Arrange.
	calls, released := 0, false
	cfg := config(t, "success", &calls, &released)
	cfg.Plan.Repeats = 2
	budget, err := evaly.NewMemoryBudget(30)
	check(t, err)
	cfg.Budget = budget
	j := recipes.Journal{ExperimentID: cfg.ID}
	cfg.Target = evaly.TargetFunc[int, int, *int](
		func(ctx context.Context, n int, tr evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
			adapter := target("success", &calls, &released)
			if len(j.Dispatches) > 0 {
				adapter.Conversion.Unit = "points"
				adapter.Conversion.Identity = "points-v2"
			}
			j.Dispatches = append(
				j.Dispatches,
				recipes.Dispatch{Action: recipes.Action{Trial: tr.ID}, ID: tr.ID, Tariff: adapter.Conversion},
			)
			return adapter.Run(ctx, n, tr)
		},
	)
	x, err := evaly.Run(t.Context(), cfg)
	check(t, err)
	j.Revision = x.Revision()
	// Act.
	report, err := j.Report(x)
	check(t, err)
	// Assert.
	if len(report.Totals) != 2 || report.Unbound[recipes.UsageKey{Grader: true}] != (recipes.Spend{Known: 2}) {
		t.Fatal(report)
	}
	for _, d := range j.Dispatches {
		k := recipes.UsageKey{Unit: d.Tariff.Unit, Conversion: d.Tariff.Identity}
		if report.Totals[k] != (recipes.Spend{Known: 1, Units: 4}) {
			t.Fatal(report)
		}
	}
	// Reusing the revision with a different tariff invalidates the whole report.
	j.Dispatches[1].Tariff.Identity = j.Dispatches[0].Tariff.Identity
	invalid, err := j.Report(x)
	if !errors.Is(err, evaly.ErrConflict) || invalid.Totals != nil {
		t.Fatal(invalid, err)
	}
}

func TestJournalFailure(t *testing.T) {
	for _, mode := range []string{"error", "setup", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			checkFailureSpend(t, mode)
		})
	}
}

func TestTariffBoundary(t *testing.T) {
	// Arrange.
	c := conversion()
	// Act.
	exact, err := c.Convert("token", receipt(10))
	check(t, err)
	c.TotalRate = math.MaxFloat64
	overflow, err := c.Convert("token", receipt(2))
	// Assert.
	if exact.Units != 10 || !exact.Known || overflow.Known || !errors.Is(err, evaly.ErrBudget) {
		t.Fatal(exact, overflow, err)
	}
}

func checkFailureSpend(t *testing.T, mode string) {
	t.Helper()
	// Arrange.
	calls, released := 0, false
	cfg := config(t, "error", &calls, &released)
	if mode == "setup" {
		life := cfg.Lifecycle.(evaly.LifecycleFuncs[*int])
		life.ResetFunc = func(context.Context, *int) error { return evaly.ErrInvalid }
		cfg.Lifecycle = life
	}
	if mode == "unknown" {
		cfg.Target = evaly.TargetFunc[int, int, *int](
			func(context.Context, int, evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
				return evaly.TargetResult[int]{Usage: evaly.Usage{Known: false, Units: 10.5}}, evaly.ErrInvalid
			},
		)
	}
	x, err := evaly.Run(t.Context(), cfg)
	check(t, err)
	trial := x.Record().Trials[0]
	d := recipes.Dispatch{Action: recipes.Action{Trial: trial.ID}, ID: "request", Tariff: conversion()}
	if mode != "error" {
		b, e := evaly.NewMemoryBudget(10)
		check(t, e)
		r, e := b.Reserve(t.Context(), d.ID, 10)
		check(t, e)
		check(t, b.Claim(t.Context(), r))
		d.OpenClaim = &r
	}
	j := recipes.Journal{ExperimentID: x.ID(), Revision: x.Revision(), Dispatches: []recipes.Dispatch{d}}
	// Act.
	report, err := j.Report(x)
	check(t, err)
	// Assert.
	got := report.Totals[recipes.UsageKey{Unit: d.Tariff.Unit, Conversion: d.Tariff.Identity}]
	switch mode {
	case "setup":
		if len(report.Totals) != 0 || len(report.Open) != 1 || calls != 0 {
			t.Fatal(report)
		}
	case "unknown":
		if got != (recipes.Spend{Unknown: 1}) || len(report.Open) != 1 || report.Open[0].OpenClaim.Units != 10 {
			t.Fatal(report)
		}
	case "error":
		if got != (recipes.Spend{Known: 1, Units: 3}) || len(report.Open) != 0 {
			t.Fatal(report)
		}
	}
}

func TestJournalOrder(t *testing.T) {
	for _, first := range []float64{1 << 53, math.MaxFloat64} {
		// Arrange.
		calls, released := 0, false
		cfg := config(t, "success", &calls, &released)
		cfg.Plan.Repeats = 3
		cfg.Plan.DispatchUnits = 0
		cfg.Budget = nil
		c := conversion()
		c.Bound = math.MaxFloat64
		j := recipes.Journal{ExperimentID: cfg.ID}
		cfg.Target = evaly.TargetFunc[int, int, *int](
			func(_ context.Context, n int, tr evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
				units := 1.0
				if len(j.Dispatches) == 0 || first == math.MaxFloat64 {
					units = first
				}
				j.Dispatches = append(
					j.Dispatches,
					recipes.Dispatch{ID: tr.ID, Action: recipes.Action{Trial: tr.ID}, Tariff: c},
				)
				return evaly.TargetResult[int]{Output: n, Usage: evaly.Usage{Known: true, Units: units}}, nil
			},
		)
		x, err := evaly.Run(t.Context(), cfg)
		check(t, err)
		j.Revision = x.Revision()
		for i := range j.Dispatches {
			j.Dispatches[0], j.Dispatches[i] = j.Dispatches[i], j.Dispatches[0]
			// Act.
			r, e := j.Report(x)
			// Assert.
			if first == math.MaxFloat64 {
				if !errors.Is(e, evaly.ErrBudget) || r.Totals != nil {
					t.Fatal("overflow", r, e)
				}
				continue
			}
			check(t, e)
			if r.Totals[recipes.UsageKey{Unit: c.Unit, Conversion: c.Identity}] != (recipes.Spend{Known: 3, Units: (1 << 53) + 2}) {
				t.Fatal("sum", r)
			}
		}
	}
}
