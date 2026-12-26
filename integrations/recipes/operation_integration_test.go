//go:build integration

package recipes_test

import (
	"context"
	"errors"
	"testing"

	"github.com/skosovsky/metry"
	"github.com/skosovsky/metry/genai"
	"github.com/skosovsky/metry/metrytest"
	"github.com/skosovsky/prompty"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/integrations/recipes"
)

func operationFixture(t *testing.T) (evaly.Experiment, evaly.DeliveryRecord) {
	t.Helper()
	calls, released := 0, false
	x, err := evaly.Run(t.Context(), config(t, "success", &calls, &released))
	check(t, err)
	env, err := evaly.NewEnvelope("experiment", x.ID(), x.Record())
	check(t, err)
	return x, evaly.DeliveryRecord{ObservationID: "delivery", Artifact: env}
}

func TestIntegrationProjectionPrivacy(t *testing.T) {
	// Arrange.
	_, d := operationFixture(t)
	sent := 0
	s := recipes.EvaluationSink{
		Policy: "safe",
		Project: func(_ context.Context, r recipes.EvaluationRecord) (recipes.EvaluationRecord, error) {
			if r.Kind == "metric" {
				r.Evaluation.Reasoning = secret
			}
			return r, nil
		},
		DeliverOne: func(context.Context, recipes.EvaluationRecord) error { sent++; return nil },
	}
	// Act.
	err := s.Deliver(t.Context(), d)
	// Assert.
	if err == nil || sent != 0 {
		t.Fatalf("text admitted: %v, delivered %d", err, sent)
	}
}

func TestIntegrationRegistryLinkIdentity(t *testing.T) {
	// Arrange.
	x, _ := operationFixture(t)
	rows, err := recipes.ProjectEvaluations(x, "safe")
	check(t, err)
	p, _ := metrytest.NewTestProvider(t)
	reg := recipes.LocalRegistry{Recorder: genai.NoopEvaluationRecorder()}
	for i := range 2 {
		ctx, span := p.SDK().TracerProvider.Tracer("host").Start(t.Context(), "call")
		h, e := metry.NewAsyncHandle(ctx)
		span.End()
		check(t, e)
		rows[0].Evaluation.TraceReference = &h
		// Act.
		err = reg.Deliver(ctx, rows[0])
		// Assert.
		if i == 0 && err != nil || i == 1 && !errors.Is(err, evaly.ErrConflict) {
			t.Fatalf("link %d: %v", i, err)
		}
	}
}

func TestIntegrationOperationLink(t *testing.T) {
	// Arrange. Capture the span at dispatch. Seal the host key after Run.
	ctx := t.Context()
	p, mem := metrytest.NewTestProvider(t, metry.WithSampler(metry.AlwaysSample()))
	tracker, err := genai.NewTrackerFromProvider(p)
	check(t, err)
	calls, released := 0, false
	cfg := config(t, "success", &calls, &released)
	op := target("success", &calls, &released)
	var entry recipes.OperationLink
	op.Open = func(c context.Context, _ int, tr evaly.TrialContext[*int]) (*prompty.Stream, error) {
		call, span := p.SDK().TracerProvider.Tracer("host").Start(c, "dispatch")
		defer span.End()
		handle, e := metry.NewAsyncHandle(call)
		entry = recipes.OperationLink{
			Key:    recipes.OperationKey{Scope: "shop", ExperimentID: cfg.ID, TrialID: tr.ID},
			Permit: true,
			Handle: handle,
		}
		return source(call, "success", &calls, &released), e
	}
	cfg.Target = op
	x, err := evaly.Run(ctx, cfg)
	check(t, err)
	entry.Key.Revision = x.Revision()
	env, err := evaly.NewEnvelope("experiment", x.ID(), x.Record())
	check(t, err)
	registry := recipes.LocalRegistry{Recorder: tracker.EvaluationRecorder()}
	lookups := 0
	sink := recipes.EvaluationSink{
		Policy: "safe",
		Correlation: &recipes.Correlation{
			Scope: "shop",
			Lookup: func(_ context.Context, k recipes.OperationKey) (*recipes.OperationLink, error) {
				lookups++
				if k != entry.Key {
					return nil, evaly.ErrConflict
				}
				return &entry, nil
			},
		},
		Project: func(_ context.Context, r recipes.EvaluationRecord) (recipes.EvaluationRecord, error) {
			if r.Evaluation.TraceReference == nil {
				return r, evaly.ErrInvalid
			}
			r.Evaluation.Association = genai.EvaluationAssociation{}
			return r, nil
		},
		DeliverOne: registry.Deliver,
	}
	// Act.
	check(t, sink.Deliver(ctx, evaly.DeliveryRecord{ObservationID: "d", Artifact: env}))
	check(t, p.ForceFlush(ctx))
	// Assert. An operation link does not imply ancestry.
	spans := mem.GetSpans()
	if len(spans) != 3 || lookups != 1 || spans[0].Name != "dispatch" {
		t.Fatalf("spans %d lookups %d", len(spans), lookups)
	}
	for i, v := range spans[1:] {
		if v.Parent.IsValid() || v.SpanContext.TraceID() == spans[0].SpanContext.TraceID() || len(v.Links) != 1 ||
			!v.Links[0].SpanContext.Equal(spans[0].SpanContext) {
			t.Fatal("wrong link or parent")
		}
		if len(v.Events) != 1 || v.Events[0].Name != "gen_ai.evaluation.result" {
			t.Fatal("missing evaluation")
		}
		fields := map[string]string{}
		for _, a := range v.Events[0].Attributes {
			fields[string(a.Key)] = a.Value.String()
		}
		_, value := fields["gen_ai.evaluation.score.value"]
		_, label := fields["gen_ai.evaluation.score.label"]
		if fields["gen_ai.evaluation.name"] == "" || label != (i == 0) || value != (i == 1) ||
			fields["gen_ai.evaluation.explanation"] != "" {
			t.Fatal("wrong GenAI attributes")
		}
	}
}

func TestIntegrationAuthorization(t *testing.T) {
	x, d := operationFixture(t)
	p, _ := metrytest.NewTestProvider(t)
	var handles []metry.AsyncHandle
	for range 2 {
		ctx, s := p.SDK().TracerProvider.Tracer("host").Start(t.Context(), "operation")
		h, err := metry.NewAsyncHandle(ctx)
		s.End()
		check(t, err)
		handles = append(handles, h)
	}
	rows, err := recipes.ProjectEvaluations(x, "safe")
	check(t, err)
	for _, mode := range []string{"scope", "revision", "trial", "experiment", "substitute", "missing", "denied", "redact"} {
		t.Run(mode, func(t *testing.T) {
			checkAuthorization(t, mode, handles, rows, d)
		})
	}
}

func TestIntegrationCaptureIdentity(t *testing.T) {
	for _, complete := range []bool{true, false} {
		// Arrange.
		sink := capture(t)
		b := recipes.CaptureBridge{Sink: sink}
		report := prompty.CaptureReport{
			InvocationID: "trial",
			Closed:       true,
			Complete:     true,
			Coverage: []prompty.CaptureStageCoverage{
				{Stage: prompty.CaptureTerminal, Accuracy: prompty.CaptureMetadata},
			},
			Observed: []prompty.CaptureStage{prompty.CaptureTerminal},
		}
		check(t, report.Validate())
		// Act.
		for i := 1; i <= 2; i++ {
			check(
				t,
				b.Record(
					t.Context(),
					evaly.Event{Version: 1, Sequence: i, Kind: "action", CorrelationID: "trial"},
					complete || i == 2,
				),
			)
		}
		b.Finish(&report)
		r := sink.Seal()
		// Assert.
		if evaly.CompleteFor(r, "action") != complete || len(r.Events) != 2 {
			t.Fatalf("coverage %+v", r)
		}
		for i, v := range r.Events {
			if v.Sequence != i+1 || v.CorrelationID != "trial" {
				t.Fatal("event identity")
			}
		}
	}
}

func checkAuthorization(
	t *testing.T,
	mode string,
	handles []metry.AsyncHandle,
	rows []recipes.EvaluationRecord,
	d evaly.DeliveryRecord,
) {
	t.Helper()
	// Arrange.
	sent, projected := 0, 0
	sink := recipes.EvaluationSink{
		Policy: "safe",
		Correlation: &recipes.Correlation{
			Scope: "shop",
			Lookup: func(_ context.Context, k recipes.OperationKey) (*recipes.OperationLink, error) {
				return lookup(mode, k, handles[0])
			},
		},
		Project: func(_ context.Context, r recipes.EvaluationRecord) (recipes.EvaluationRecord, error) {
			projected++
			if mode == "substitute" && r.Kind == "metric" {
				*r.Evaluation.TraceReference = handles[1]
			}
			if mode == "redact" {
				r.Evaluation.TraceReference = nil
			}
			return r, nil
		},
		DeliverOne: func(_ context.Context, r recipes.EvaluationRecord) error {
			if r.Evaluation.TraceReference != nil ||
				r.Evaluation.Association != rows[sent].Evaluation.Association ||
				r.Evaluation.ObservationID != rows[sent].Evaluation.ObservationID {
				t.Fatal("identity or permission")
			}
			sent++
			return nil
		},
	}
	// Act.
	err := sink.Deliver(t.Context(), d)
	// Assert.
	switch mode {
	case "redact", "denied", "missing":
		if err != nil || sent != 2 {
			t.Fatal(err, sent)
		}
	default:
		if !errors.Is(err, evaly.ErrConflict) || sent != 0 || mode != "substitute" && projected != 0 {
			t.Fatal(err, sent, projected)
		}
	}
}
func lookup(mode string, k recipes.OperationKey, h metry.AsyncHandle) (*recipes.OperationLink, error) {
	switch mode {
	case "missing":
		return nil, nil //nolint:nilnil // No operation in the journal.
	case "scope":
		k.Scope = "other"
	case "revision":
		k.Revision = "other"
	case "trial":
		k.TrialID = "other"
	case "experiment":
		k.ExperimentID = "other"
	}
	return &recipes.OperationLink{Key: k, Permit: mode != "denied", Handle: h}, nil
}

func TestIntegrationZeroAndMissingEvents(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	p, mem := metrytest.NewTestProvider(t, metry.WithSampler(metry.AlwaysSample()))
	tracker, err := genai.NewTrackerFromProvider(p)
	check(t, err)
	registry := recipes.LocalRegistry{Recorder: tracker.EvaluationRecorder()}
	calls, released := 0, false
	cfg := config(t, "success", &calls, &released)
	metric := evaly.Metric{
		Name:          "quality",
		Unit:          "ratio",
		ScaleRevision: "v1",
		Minimum:       0,
		Maximum:       1,
		Direction:     "higher",
		Value:         0,
	}
	cfg.Graders = []evaly.Grader[int, int, int]{
		evaly.GraderFunc[int, int, int]{
			Identity: evaly.GraderRevision{ID: "zero", Implementation: "1", Rubric: "quality"},
			Evaluate: func(context.Context, evaly.View[int, int, int]) (evaly.Grade, error) {
				return evaly.Grade{
					Status:  evaly.Scored,
					Metrics: []evaly.Metric{metric},
					Usage:   evaly.Usage{Known: true},
				}, nil
			},
		},
		evaly.GraderFunc[int, int, int]{
			Identity: evaly.GraderRevision{ID: "absent", Implementation: "1", Rubric: "quality"},
			Evaluate: func(context.Context, evaly.View[int, int, int]) (evaly.Grade, error) {
				return evaly.Grade{
					Status:  evaly.InsufficientEvidence,
					Reasons: []string{secret},
					Usage:   evaly.Usage{Known: true},
				}, nil
			},
		},
		evaly.GraderFunc[int, int, int]{
			Identity: evaly.GraderRevision{ID: "failure", Implementation: "1", Rubric: "quality"},
			Evaluate: func(context.Context, evaly.View[int, int, int]) (evaly.Grade, error) {
				return evaly.Grade{Usage: evaly.Usage{Known: true}}, evaly.ErrInvalid
			},
		},
	}
	x, err := evaly.Run(ctx, cfg)
	check(t, err)
	// Act.
	rows, err := recipes.ProjectEvaluations(x, "safe")
	check(t, err)
	for _, r := range rows {
		check(t, registry.Deliver(ctx, r))
	}
	check(t, p.ForceFlush(ctx))
	// Assert.
	spans := mem.GetSpans()
	if len(rows) != 3 || rows[0].Metric == nil || *rows[0].Metric != metric || len(spans) != 3 {
		t.Fatal("missing sidecar or result")
	}
	want := []string{"succeeded", "skipped", "failed"}
	for i, s := range spans {
		if len(s.Links) != 0 || s.Parent.IsValid() || len(s.Events) != 1 ||
			s.Events[0].Name != "gen_ai.evaluation.result" {
			t.Fatal("standalone event")
		}
		fields := map[string]string{}
		for _, kv := range s.Events[0].Attributes {
			if string(kv.Key) == "gen_ai.evaluation.score.value" && kv.Value.Type().String() != "FLOAT64" {
				t.Fatal("wrong score type")
			}
			fields[string(kv.Key)] = kv.Value.String()
		}
		_, label := fields["gen_ai.evaluation.score.label"]
		_, explanation := fields["gen_ai.evaluation.explanation"]
		value, present := fields["gen_ai.evaluation.score.value"]
		if label || explanation || fields["gen_ai.evaluation.name"] == "" ||
			fields["metry.evaluation.status"] != want[i] ||
			present != (i == 0) ||
			present && value != "0" {
			t.Fatal("wrong event", fields)
		}
	}
}
func TestIntegrationBatchIdentity(t *testing.T) {
	// Arrange.
	_, d1 := operationFixture(t)
	calls, released := 0, false
	cfg := config(t, "text-only", &calls, &released)
	x, err := evaly.Run(t.Context(), cfg)
	check(t, err)
	d2 := d1
	d2.Artifact, err = evaly.NewEnvelope("experiment", x.ID(), x.Record())
	check(t, err)
	if d1.Artifact.ID != d2.Artifact.ID || d1.Artifact.Checksum == d2.Artifact.Checksum {
		t.Fatal("fixture")
	}
	reg := recipes.LocalRegistry{Recorder: genai.NoopEvaluationRecorder()}
	n := 0
	sink := recipes.EvaluationSink{
		Policy:       "p",
		BindDelivery: reg.BindDelivery,
		Project:      func(_ context.Context, r recipes.EvaluationRecord) (recipes.EvaluationRecord, error) { return r, nil },
		DeliverOne:   func(ctx context.Context, r recipes.EvaluationRecord) error { n++; return reg.Deliver(ctx, r) },
	}
	// Act.
	a := evaly.Export(t.Context(), sink, d1)
	b := evaly.Export(t.Context(), sink, d2)
	// Assert.
	if a.State != "delivered" || b.Reason != "conflict" || n != 2 {
		t.Errorf("a=%+v b=%+v calls=%d", a, b, n)
	}
	// Arrange.
	n = 0
	d2.ObservationID = ""
	// Act.
	err = sink.Deliver(t.Context(), d2)
	// Assert.
	if !errors.Is(err, evaly.ErrInvalid) || n != 0 {
		t.Errorf("empty id accepted err=%v calls=%d", err, n)
	}
}

func TestIntegrationConcurrentBatch(t *testing.T) {
	// Arrange.
	_, d := operationFixture(t)
	p, mem := metrytest.NewTestProvider(t, metry.WithSampler(metry.AlwaysSample()))
	tracker, err := genai.NewTrackerFromProvider(p)
	check(t, err)
	reg := recipes.LocalRegistry{Recorder: tracker.EvaluationRecorder()}
	s := recipes.EvaluationSink{
		Policy:     "safe",
		DeliverOne: reg.Deliver,
		Project:    func(_ context.Context, r recipes.EvaluationRecord) (recipes.EvaluationRecord, error) { return r, nil },
	}
	if s.Capabilities().Deduplication {
		t.Fatal("unbound batch")
	}
	s.BindDelivery = reg.BindDelivery
	replies := make(chan evaly.Delivery, 8)
	// Act.
	for i := range 8 {
		attempt := s
		if i%2 != 0 {
			attempt.Policy = "other"
		}
		go func() { replies <- evaly.Export(t.Context(), attempt, d) }()
	}
	delivered, conflicts := 0, 0
	for range 8 {
		result := <-replies
		if result.State == "delivered" {
			delivered++
		}
		if result.Reason == "conflict" {
			conflicts++
		}
	}
	check(t, p.ForceFlush(t.Context()))
	// Assert.
	if delivered != 4 || conflicts != 4 || len(mem.GetSpans()) != 2 {
		t.Fatal(delivered, conflicts, len(mem.GetSpans()))
	}
}
func TestIntegrationPreviouslyAcceptedMetric(t *testing.T) {
	// Arrange
	x, d := operationFixture(t)
	rows, e := recipes.ProjectEvaluations(x, "p")
	check(t, e)
	p, mem := metrytest.NewTestProvider(t, metry.WithSampler(metry.AlwaysSample()))
	tracker, e := genai.NewTrackerFromProvider(p)
	check(t, e)
	r := recipes.LocalRegistry{Recorder: tracker.EvaluationRecorder()}
	check(t, r.Deliver(t.Context(), rows[1]))
	check(t, p.ForceFlush(t.Context()))
	before := len(mem.GetSpans())
	s := recipes.EvaluationSink{
		Policy:       "p",
		BindDelivery: r.BindDelivery,
		DeliverOne:   r.Deliver,
		Project: func(_ context.Context, v recipes.EvaluationRecord) (recipes.EvaluationRecord, error) {
			v.Evaluation.Association = genai.EvaluationAssociation{}
			return v, nil
		},
	}
	// Act
	err := s.Deliver(t.Context(), d)
	check(t, p.ForceFlush(t.Context()))
	// Assert
	if !errors.Is(err, evaly.ErrConflict) || len(mem.GetSpans()) != before {
		t.Errorf("error=%v before=%d after=%d", err, before, len(mem.GetSpans()))
	}
}
func TestIntegrationInvalidPolicy(t *testing.T) {
	// Arrange
	_, d := operationFixture(t)
	r := recipes.LocalRegistry{Recorder: genai.NoopEvaluationRecorder()}
	s := recipes.EvaluationSink{
		Policy:       "p\xff",
		BindDelivery: r.BindDelivery,
		DeliverOne:   r.Deliver,
		Project:      func(_ context.Context, v recipes.EvaluationRecord) (recipes.EvaluationRecord, error) { return v, nil },
	}
	// Act
	errA := s.Deliver(t.Context(), d)
	s.Policy = "p\xfe"
	errB := s.Deliver(t.Context(), d)
	// Assert
	if !errors.Is(errA, evaly.ErrInvalid) || !errors.Is(errB, evaly.ErrInvalid) {
		t.Error("two distinct policies accepted for same delivery ID")
	}
}
func TestIntegrationPriorStandaloneThenLinked(t *testing.T) {
	// Arrange
	x, d := operationFixture(t)
	rows, e := recipes.ProjectEvaluations(x, "p")
	check(t, e)
	p, mem := metrytest.NewTestProvider(t, metry.WithSampler(metry.AlwaysSample()))
	tracker, e := genai.NewTrackerFromProvider(p)
	check(t, e)
	r := recipes.LocalRegistry{Recorder: tracker.EvaluationRecorder()}
	ctx, span := p.SDK().TracerProvider.Tracer("host").Start(t.Context(), "op")
	handle, e := metry.NewAsyncHandle(ctx)
	check(t, e)
	span.End()
	entry := recipes.OperationLink{
		Key: recipes.OperationKey{
			Scope:        "shop",
			ExperimentID: x.ID(),
			Revision:     x.Revision(),
			TrialID:      x.Record().Trials[0].ID,
		},
		Permit: true,
		Handle: handle,
	}
	check(t, r.Deliver(t.Context(), rows[1]))
	check(t, p.ForceFlush(t.Context()))
	before := len(mem.GetSpans())
	s := recipes.EvaluationSink{
		Policy:       "p",
		BindDelivery: r.BindDelivery,
		DeliverOne:   r.Deliver,
		Correlation: &recipes.Correlation{
			Scope:  "shop",
			Lookup: func(context.Context, recipes.OperationKey) (*recipes.OperationLink, error) { return &entry, nil },
		},
		Project: func(_ context.Context, v recipes.EvaluationRecord) (recipes.EvaluationRecord, error) { return v, nil },
	}
	// Act
	err := s.Deliver(t.Context(), d)
	check(t, p.ForceFlush(t.Context()))
	// Assert
	if !errors.Is(err, evaly.ErrConflict) || len(mem.GetSpans()) != before {
		t.Errorf("error=%v before=%d after=%d", err, before, len(mem.GetSpans()))
	}
}
func TestIntegrationInvalidSidecar(t *testing.T) {
	// Arrange
	x, _ := operationFixture(t)
	rows, e := recipes.ProjectEvaluations(x, "p")
	check(t, e)
	r := recipes.LocalRegistry{Recorder: genai.NoopEvaluationRecorder()}
	// Act
	rows[1].Metric.Unit = "p\xff"
	errA := r.Deliver(t.Context(), rows[1])
	rows[1].Metric.Unit = "p\xfe"
	errB := r.Deliver(t.Context(), rows[1])
	// Assert
	if !errors.Is(errA, evaly.ErrInvalid) || !errors.Is(errB, evaly.ErrInvalid) {
		t.Error("two distinct metric units accepted for same measurement ID")
	}
}

func TestIntegrationDeliveryUTF8(t *testing.T) {
	// Arrange.
	x, d := operationFixture(t)
	d.ObservationID = "bad\xff"
	n := 0
	s := recipes.EvaluationSink{
		Policy:     "p",
		Project:    func(_ context.Context, v recipes.EvaluationRecord) (recipes.EvaluationRecord, error) { return v, nil },
		DeliverOne: func(context.Context, recipes.EvaluationRecord) error { n++; return nil },
	}
	// Act.
	result := evaly.Export(t.Context(), s, d)
	direct := s.Deliver(t.Context(), d)
	_, err := recipes.ProjectEvaluations(x, "bad\xfe")
	// Assert.
	if result.Reason != "invalid" || !errors.Is(direct, evaly.ErrInvalid) || !errors.Is(err, evaly.ErrInvalid) ||
		n != 0 {
		t.Fatal("malformed identity accepted", n)
	}
}

func TestIntegrationPendingChild(t *testing.T) {
	// Arrange. Simulate interruption after binding but before the first receipt.
	x, d := operationFixture(t)
	rows, err := recipes.ProjectEvaluations(x, "p")
	check(t, err)
	reg := recipes.LocalRegistry{Recorder: genai.NoopEvaluationRecorder()}
	s := recipes.EvaluationSink{
		Policy:       "p",
		BindDelivery: reg.BindDelivery,
		Project:      func(_ context.Context, v recipes.EvaluationRecord) (recipes.EvaluationRecord, error) { return v, nil },
		DeliverOne:   func(context.Context, recipes.EvaluationRecord) error { return evaly.ErrDelivery },
	}
	// Act.
	first := s.Deliver(t.Context(), d)
	rows[1].Evaluation.Association = genai.EvaluationAssociation{}
	conflict := reg.Deliver(t.Context(), rows[1])
	s.DeliverOne = reg.Deliver
	retry := s.Deliver(t.Context(), d)
	// Assert.
	if !errors.Is(first, evaly.ErrDelivery) || !errors.Is(conflict, evaly.ErrConflict) || retry != nil {
		t.Fatal(first, conflict, retry)
	}
}
