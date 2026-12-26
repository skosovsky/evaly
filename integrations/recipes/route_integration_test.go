//go:build integration

package recipes_test

import (
	"context"
	"errors"
	"iter"
	"testing"

	"github.com/skosovsky/flowy"
	"github.com/skosovsky/prompty"
	"github.com/skosovsky/routery"

	"github.com/skosovsky/evaly"
)

func TestIntegrationFinanceCheckpointFailure(t *testing.T) {
	for _, mode := range []string{"early", "late"} {
		// Arrange. A runner without a checkpointer cannot persist the canceled state.
		f := octoberReport(mode)
		ctx, cancel := context.WithCancel(t.Context())
		f.cancel = cancel
		g := flowy.NewGraph[int, contribution](func(_, v int) int { return v })
		g.AddNode("report", func(c context.Context, n int) (int, flowy.Directive, error) {
			got, e := f.query(c)
			if e != nil {
				return n, flowy.End(), e
			}
			return n, flowy.Effect(flowy.End(), got), nil
		}).AllowNoOutgoingRoute("report").SetEntryPoint("report")
		graph, err := g.Compile()
		check(t, err)
		// Act.
		result, err := graph.NewRunner(nil).Start(ctx, october, 0)
		cancel()
		// Assert.
		if !errors.Is(err, context.Canceled) || !errors.Is(err, flowy.ErrCheckpointerRequired) || result == nil ||
			len(result.Effects) != 0 {
			t.Fatal(mode, err)
		}
	}
}

var (
	errRead    = errors.New("read")
	errClose   = errors.New("close")
	errObserve = errors.New("observer")
)

type routeFixture struct {
	mode                      string
	opened, closed, projected int
	unwound, terminal         bool
	cancel                    context.CancelFunc
}

func (r *routeFixture) frames(_ context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
	return func(yield func(*prompty.ResponseChunk, error) bool) {
		defer func() { r.unwound = true }()
		if !yield(&prompty.ResponseChunk{Kind: prompty.StreamUsage, Usage: receipt(3)}, nil) {
			return
		}
		if r.mode == "eof" {
			return
		}
		if r.mode == "joined" {
			yield(nil, errRead)
			return
		}
		part := prompty.ContentPart(prompty.TextPart{Text: "answer"})
		outcome := prompty.OutcomeCompleted
		switch r.mode {
		case "tool", "completed-call", "mixed":
			part = prompty.ToolCallPart{ID: "req-42", Name: "payroll", ArgsChunk: firstArgs}
			if r.mode == "tool" {
				outcome = prompty.OutcomeToolCalls
			}
		case "paused":
			outcome = prompty.OutcomePaused
		case "refusal":
			outcome = prompty.OutcomeRefusal
		case "incomplete":
			outcome = prompty.OutcomeIncomplete
		}
		if r.mode == "mixed" &&
			!yield(
				&prompty.ResponseChunk{
					Kind:     prompty.StreamDelta,
					Identity: prompty.StreamIdentity{PartIDs: []string{"text"}},
					Content:  []prompty.ContentPart{prompty.TextPart{Text: "answer"}},
				},
				nil,
			) {
			return
		}
		if !yield(
			&prompty.ResponseChunk{
				Kind:     prompty.StreamDelta,
				Identity: prompty.StreamIdentity{PartIDs: []string{"part"}},
				Content:  []prompty.ContentPart{part},
			},
			nil,
		) {
			return
		}
		yield(&prompty.ResponseChunk{Kind: prompty.StreamFinish, Outcome: outcome}, nil)
	}
}

func (r *routeFixture) run(ctx context.Context, sink evaly.EvidenceSink) (evaly.TargetResult[int], error) {
	leaf := func(call routery.RouteCall[int]) (routery.BasicRouteResult[*prompty.Stream], error) {
		r.opened++
		stream := prompty.NewStream(call.Context, prompty.StreamNative, r.frames)
		result := routery.BasicHandled(stream)
		result.Lifetime = routery.NewLifetime(func() error {
			r.closed++
			if !r.unwound {
				return errObserve
			}
			if r.mode == "joined" {
				r.cancel()
				return errClose
			}
			return nil
		})
		return result, nil
	}
	route := routery.Bulkhead[int, routery.BasicKind, routery.BasicReason, *prompty.Stream](1)(leaf)
	var lifetime *routery.Lifetime
	calls, released := 0, false
	adapter := target("success", &calls, &released)
	adapter.Open = func(c context.Context, n int, _ evaly.TrialContext[*int]) (*prompty.Stream, error) {
		result, err := routery.InvokeRouteHandler(c, n, route)
		lifetime = result.Lifetime
		return result.Payload, err
	}
	adapter.CloseTransport = func(*prompty.Stream) error { return lifetime.Close() }
	adapter.Observe = func(_ context.Context, v *prompty.ResponseChunk, _ evaly.TrialContext[*int]) error {
		if v.Kind == prompty.StreamTerminal {
			r.terminal = true
		}
		if r.mode == "observer" && v.Kind == prompty.StreamDelta {
			return errObserve
		}
		return nil
	}
	adapter.Project = func(_ context.Context, response *prompty.Response, _ evaly.TrialContext[*int]) (int, error) {
		r.projected++
		if !r.terminal || !r.unwound || r.closed != 1 || response.Outcome != prompty.OutcomeCompleted {
			return 0, errObserve
		}
		if r.mode == "cancel" {
			r.cancel()
		}
		if r.mode == "decode" {
			return 7, errReport
		}
		return 7, nil
	}
	return adapter.Run(ctx, 1, evaly.TrialContext[*int]{ID: "route", Evidence: sink})
}

func TestIntegrationFinanceStream(t *testing.T) {
	for _, mode := range []string{"success", "refusal", "paused", "incomplete", "tool", "completed-call", "mixed", "eof", "joined", "observer", "cancel", "decode"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := routeFixture{mode: mode, cancel: cancel}
			// Act.
			got, err := r.run(ctx, capture(t))
			// Assert.
			if r.opened != 1 || !r.unwound || r.closed != 1 || !got.Usage.Known || got.Usage.Units != 3 {
				t.Fatal(r, got, err)
			}
			r.assertStream(t, got, err)
		})
	}
}

func (r *routeFixture) assertStream(t *testing.T, got evaly.TargetResult[int], err error) {
	t.Helper()
	mode := r.mode
	if mode == "success" {
		if err != nil || got.Output != 7 || r.projected != 1 {
			t.Fatal(r, got, err)
		}
		return
	}
	if err == nil || got.Output != 0 || (mode != "cancel" && mode != "decode" && r.projected != 0) {
		t.Fatal(r, got, err)
	}
	if mode == "joined" &&
		(!errors.Is(err, context.Canceled) || !errors.Is(err, errClose) || !errors.Is(err, errRead)) {
		t.Fatal(err)
	}
	want := map[string]error{
		"cancel":         context.Canceled,
		"decode":         errReport,
		"observer":       errObserve,
		"tool":           prompty.ErrResponseOutcome,
		"completed-call": prompty.ErrResponseOutcome,
		"mixed":          prompty.ErrResponseOutcome,
		"refusal":        prompty.ErrResponseOutcome,
		"incomplete":     prompty.ErrResponseOutcome,
		"paused":         prompty.ErrResponseOutcome,
		"eof":            evaly.ErrUnsupported,
	}
	if mode != "joined" && !errors.Is(err, want[mode]) {
		t.Fatal(err)
	}
}

func TestIntegrationOpenCancellation(t *testing.T) {
	// Arrange.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls, released := 0, false
	adapter := target("success", &calls, &released)
	adapter.Open = func(context.Context, int, evaly.TrialContext[*int]) (*prompty.Stream, error) {
		cancel()
		return nil, errRead
	}
	trial := evaly.TrialContext[*int]{ID: "open", Evidence: capture(t)}
	// Act.
	out, err := adapter.Run(ctx, 1, trial)
	// Assert.
	if !errors.Is(err, context.Canceled) || !errors.Is(err, errRead) || out.Output != 0 || out.Usage.Known {
		t.Fatal(out, err)
	}
}
