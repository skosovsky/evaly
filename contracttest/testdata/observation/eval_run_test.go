package consumer

import (
	"context"
	"fmt"
	"os"
	"time"

	"errors"
	"testing"

	"github.com/skosovsky/metry"
	"github.com/skosovsky/metry/metrytest"
	"github.com/skosovsky/prompty"
	otelp "github.com/skosovsky/prompty/ext/otelprompty"
	"go.opentelemetry.io/otel/trace"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/integrations/recipes"
)

// The application owns isolation, effect policy and the final gate.
func addition(
	ctx context.Context,
	cleanup error,
	repeats int,
) (evaly.Experiment, recipes.Journal, evaly.SavedView[int, int, int]) {
	codec := evaly.JSONCodec[int]{ID: "integer", Version: "1"}
	reference := 3
	dataset, err := (evaly.DatasetDraft[int, int]{
		Cases: []evaly.Case[int, int]{{ID: "addition", Input: 2, Reference: &reference}}, Selection: "all",
	}).Seal(codec, codec)
	if err != nil {
		panic(err)
	}
	var saved evaly.SavedView[int, int, int]
	j := recipes.Journal{ExperimentID: "quickstart"}
	original := evaly.GraderRevision{ID: "exact", Implementation: "1", Rubric: "equal-v1"}
	config := evaly.RunConfig[int, int, int, struct{}]{
		ID:          "quickstart",
		Dataset:     dataset,
		OutputCodec: codec,
		Lifecycle: evaly.LifecycleFuncs[struct{}]{
			IdentityValue: evaly.LifecycleIdentity{Fixture: "empty-v1", Reset: "empty-v1", Isolation: evaly.Isolated},
			PrepareFunc:   func(context.Context, string) (struct{}, error) { return struct{}{}, nil },
			ResetFunc:     func(context.Context, struct{}) error { return nil },
			CleanupFunc:   func(context.Context, struct{}) error { return cleanup },
		},
		Target: evaly.TargetFunc[int, int, struct{}](
			func(ctx context.Context, input int, trial evaly.TrialContext[struct{}]) (evaly.TargetResult[int], error) {
				// Single worker. A production host commits this row before dispatch.
				tariff := tokens()
				j.Dispatches = append(
					j.Dispatches,
					recipes.Dispatch{ID: "call-" + trial.ID, Action: recipes.Action{Trial: trial.ID}, Tariff: tariff},
				)
				response, invokeErr := otelp.WithTracing(otelp.WithTracerProvider(trace.SpanFromContext(ctx).TracerProvider()))(
					fake{usage: counter(4)},
				).Execute(ctx, &prompty.PromptExecution{})
				if invokeErr != nil {
					return evaly.TargetResult[int]{}, invokeErr
				}
				if response.Outcome != prompty.OutcomeCompleted {
					return evaly.TargetResult[int]{}, fmt.Errorf("unexpected outcome")
				}
				recordErr := trial.Evidence.Record(
					ctx,
					evaly.Event{Version: 1, Sequence: 1, Kind: "operation", CorrelationID: trial.ID},
				)
				usage, convertErr := tariff.Convert("token", response.Usage)
				return evaly.TargetResult[int]{Output: input + 1, Usage: usage}, errors.Join(recordErr, convertErr)
			},
		),
		Capture: evaly.CaptureConfig{
			Policy: evaly.FieldPolicy{
				ID: "no-payload-v1",
			},
			KnownKinds: []string{"operation"},
			MaxEvents:  1,
			MaxBytes:   1024,
		},
		ProjectionRevision: "permitted-v1",
		Project: func(_ context.Context, cs evaly.Case[int, int], output int, evidence evaly.EvidenceRecord) (evaly.View[int, int, int], error) {
			v := evaly.View[int, int, int]{Case: cs, Output: output, Evidence: evidence}
			snapshot, e := evaly.SaveView(v, "permitted-v1", codec, codec, codec)
			saved = snapshot
			return v, e
		},
		Graders: []evaly.Grader[int, int, int]{evaly.GraderFunc[int, int, int]{
			Identity: original,
			Evaluate: func(_ context.Context, view evaly.View[int, int, int]) (evaly.Grade, error) {
				trial := view.Evidence.Events[0].CorrelationID
				j.Dispatches = append(
					j.Dispatches,
					recipes.Dispatch{
						ID:     "judge-" + trial,
						Action: recipes.Action{Trial: trial, Grader: original},
						Tariff: tokens(),
					},
				)
				return evaly.Grade{
					Status: evaly.Scored,
					Usage:  evaly.Usage{Known: true},
					Assertions: []evaly.Assertion{
						{Name: "equal", Pass: view.Case.Reference != nil && view.Output == *view.Case.Reference},
					},
				}, nil
			},
		}},
		Plan: evaly.RunPlan{
			Repeats: repeats, Concurrency: 1, MaxAttempts: 1, Timeout: time.Second,
			CleanupTimeout: time.Second, AssertionPolicy: "all",
		},
		Provenance: evaly.Provenance{Target: "add-one-v1", Unknown: []string{"model", "prompt", "tools", "policy"}},
	}
	experiment, err := evaly.Run(ctx, config)
	if err != nil {
		panic(err)
	}
	directory, err := os.MkdirTemp("", "compat-eval-artifact-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(directory)
	store, err := evaly.OpenFileStore(directory)
	if err != nil {
		panic(err)
	}
	if err = evaly.SaveExperiment(ctx, store, experiment); err != nil {
		panic(err)
	}
	loaded, err := evaly.LoadExperiment(ctx, store, config.ID)
	if err != nil || loaded.Revision() != experiment.Revision() {
		panic("artifact mismatch")
	}
	if loaded.ID() != config.ID {
		panic("experiment identity")
	}
	for i, trial := range loaded.Record().Trials {
		if trial.ID == "" || trial.ID != experiment.Record().Trials[i].ID || len(trial.Evidence.Events) != 1 ||
			trial.Evidence.Events[0].CorrelationID != trial.ID {
			panic("trial identity")
		}
	}
	j.Revision = loaded.Revision()
	return loaded, j, saved
}

func Example_evalyPromptyRun() {
	for _, cleanup := range []error{nil, errors.New("cleanup")} {
		x, _, _ := addition(context.Background(), cleanup, 1)
		trial := x.Record().Trials[0]
		results, err := recipes.ProjectEvaluations(x, "safe")
		if err != nil || len(results) != 1 || results[0].Evaluation.Association.ExperimentID != x.ID() ||
			results[0].Evaluation.Association.TrialID != trial.ID {
			panic("association")
		}
		quality, scored := evaly.AssertionOutcome(trial.Grades, "all")
		healthy := trial.Status == evaly.Completed && trial.Cleanup.State == "completed" && trial.UsageError == ""
		coverage := evaly.CompleteFor(trial.Evidence, "operation")
		// This fixture permits one recorded arithmetic operation per trial.
		fmt.Println(quality && scored, healthy, quality && scored && healthy && coverage)
	}
	// Output:
	// true true true
	// true false false
}

func TestSamplingOff(t *testing.T) {
	// Arrange.
	p, mem := metrytest.NewTestProvider(t, metry.WithSampler(metry.NeverSample()))
	ctx, root := p.SDK().TracerProvider.Tracer("host").Start(t.Context(), "run")
	// Act.
	x, _, _ := addition(ctx, nil, 2)
	root.End()
	if err := p.ForceFlush(ctx); err != nil {
		t.Fatal(err)
	}
	// Assert.
	trials := x.Record().Trials
	if len(mem.GetSpans()) != 0 || len(trials) != 2 || trials[0].ID == trials[1].ID {
		t.Fatal("sampling or repeat")
	}
	for _, trial := range trials {
		if !evaly.CompleteFor(trial.Evidence, "operation") || len(trial.Grades) != 1 ||
			trial.Grades[0].Status != evaly.Scored {
			t.Fatal("sampled out effect or grade")
		}
	}
}

func tokens() recipes.Conversion {
	return recipes.Conversion{
		Identity:   "tokens-v1",
		Unit:       "credit",
		SourceUnit: "token",
		Mode:       "total",
		TotalRate:  1,
		Bound:      10,
	}
}
func counter(n int) prompty.Usage {
	return prompty.Usage{TotalTokens: n, Known: []prompty.UsageCounter{prompty.UsageTotal}}
}

func Example_usageReport() {
	ctx := context.Background()
	x, j, saved := addition(ctx, nil, 1)
	trial := x.Record().Trials[0].ID
	revision := evaly.GraderRevision{ID: "judge", Implementation: "2", Rubric: "quality"}
	action := recipes.Action{Job: "rerun", Trial: trial, Grader: revision}
	price := tokens()
	j.Dispatches = append(j.Dispatches, recipes.Dispatch{ID: "rerun-" + trial, Action: action, Tariff: price})
	judge := evaly.GraderFunc[int, int, int]{
		Identity: revision,
		Evaluate: func(context.Context, evaly.View[int, int, int]) (evaly.Grade, error) {
			u, err := price.Convert("token", counter(2))
			return evaly.Grade{
				Usage:      u,
				Status:     evaly.Scored,
				Assertions: []evaly.Assertion{{Name: "quality", Pass: true}},
			}, err
		},
	}
	a, err := evaly.Rescore(ctx, saved, []evaly.Grader[int, int, int]{judge}, j.Revision, trial, "rescore")
	if err != nil {
		panic(err)
	}
	j.Regrades = []recipes.Regrade{{Job: action.Job, Result: a}}
	report, err := j.Report(x)
	if err != nil {
		panic(err)
	}
	key := recipes.UsageKey{Unit: price.Unit, Conversion: price.Identity}
	for _, k := range []recipes.UsageKey{key, {Unit: key.Unit, Conversion: key.Conversion, Grader: true}, {Unit: key.Unit, Conversion: key.Conversion, Grader: true, Job: action.Job}} {
		s := report.Totals[k]
		fmt.Println(k.Unit, k.Conversion, s.Units, s.Known, s.Unknown)
	}
	fmt.Println("unbound", len(report.Unbound), "open", len(report.Open))
	// Output:
	// credit tokens-v1 4 1 0
	// credit tokens-v1 0 1 0
	// credit tokens-v1 2 1 0
	// unbound 0 open 0
}
