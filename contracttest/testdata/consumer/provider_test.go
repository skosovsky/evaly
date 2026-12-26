package consumer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "github.com/skosovsky/evaly/integrations/recipes"
	"github.com/skosovsky/metry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestUpstreamResource(t *testing.T) {
	// Arrange.
	out := tracetest.NewInMemoryExporter()
	// Act.
	p, err := metry.New(t.Context(), metry.WithServiceName("audit"), metry.WithExporter(out))
	// Assert.
	if err != nil {
		if len(out.GetSpans()) != 0 {
			t.Fatal("export before initialization")
		}
		t.Fatalf("before export: %v", err)
	}
	if err = p.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestUpstreamQuery(t *testing.T) {
	for _, mode := range []string{"New", "FromSDK"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			ctx := t.Context()
			out := tracetest.NewInMemoryExporter()
			var p *metry.Provider
			var err error
			if mode == "New" {
				p, err = metry.New(ctx, metry.WithServiceName("audit"), metry.WithExporter(out), metry.WithSampler(sdktrace.AlwaysSample()))
			} else {
				tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(out))
				defer closeProvider(t, tp.Shutdown)
				p, err = metry.FromSDK(metry.SDKDependencies{TracerProvider: tp, MeterProvider: noop.NewMeterProvider(), Propagator: propagation.TraceContext{}})
			}
			if err != nil {
				t.Fatal(err)
			}
			defer closeProvider(t, p.Shutdown)
			var received string
			h := metry.HTTPHandler(p, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				received = r.URL.Query().Get("q")
			}), "audit")
			req := httptest.NewRequest("GET", "http://example.test/start?q=AUDIT_MARKER", nil)
			// Act.
			h.ServeHTTP(httptest.NewRecorder(), req)
			err = p.ForceFlush(ctx)
			// Assert.
			if err != nil || received != "AUDIT_MARKER" {
				t.Fatalf("delivery %q: %v", received, err)
			}
			spans := out.GetSpans()
			if len(spans) != 1 || spans[0].SpanKind != trace.SpanKindServer || spans[0].Name != "audit" {
				t.Fatalf("unexpected spans: %+v", spans)
			}
			data, err := json.Marshal(spans)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"url.query", "AUDIT_MARKER"} {
				// Resource.MarshalJSON encodes attributes only.
				if strings.Contains(string(data), key) || strings.Contains(spans[0].Resource.SchemaURL(), key) || containsBytes(spans[0], key) {
					t.Errorf("exported %s", key)
				}
			}
		})
	}
}

func closeProvider(t *testing.T, shutdown func(context.Context) error) {
	t.Helper()
	if err := shutdown(t.Context()); err != nil {
		t.Error(err)
	}
}

// JSON represents byte attributes as base64. Inspect the underlying bytes
// as well, including values nested in heterogeneous slices and maps.
func containsBytes(span tracetest.SpanStub, marker string) bool {
	groups := [][]attribute.KeyValue{span.Attributes, span.Resource.Attributes(), span.InstrumentationScope.Attributes.ToSlice(), span.InstrumentationLibrary.Attributes.ToSlice()}
	for _, event := range span.Events {
		groups = append(groups, event.Attributes)
	}
	for _, link := range span.Links {
		groups = append(groups, link.Attributes)
	}
	for _, group := range groups {
		for _, kv := range group {
			if valueContains(kv.Value, marker) {
				return true
			}
		}
	}
	return false
}

func valueContains(v attribute.Value, marker string) bool {
	if strings.Contains(string(v.AsByteSlice()), marker) {
		return true
	}
	for _, item := range v.AsSlice() {
		if valueContains(item, marker) {
			return true
		}
	}
	for _, kv := range v.AsMap() {
		if valueContains(kv.Value, marker) {
			return true
		}
	}
	return false
}

func TestTelemetryOracle(t *testing.T) {
	// Arrange.
	kv := attribute.Slice("outer", attribute.MapValue(attribute.ByteSlice("inner", []byte("url.query=q=AUDIT_MARKER"))))
	span := tracetest.SpanStub{Events: []sdktrace.Event{{Attributes: []attribute.KeyValue{kv}}}, Resource: resource.Empty()}
	// Act.
	key, marker := containsBytes(span, "url.query"), containsBytes(span, "AUDIT_MARKER")
	// Assert.
	if !key || !marker || containsBytes(span, "unrelated") {
		t.Fatal("binary attribute check failed")
	}
}
