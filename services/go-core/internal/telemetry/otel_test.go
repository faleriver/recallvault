package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestInitNoopWhenEndpointEmpty(t *testing.T) {
	shutdown, active, err := Init(context.Background(), "recallvault-test", "")
	if err != nil {
		t.Fatalf("Init empty endpoint: %v", err)
	}
	if active || IsEnabled() {
		t.Fatal("expected noop tracing when endpoint is empty")
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("noop shutdown: %v", err)
	}
}

func TestTracePropagationHTTPToStreamToGRPCMetadata(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	// Install test tracer provider + W3C propagator
	_, _, _ = Init(context.Background(), "recallvault-test", "")
	otel.SetTracerProvider(tp)
	enabled.Store(true)
	defer enabled.Store(false)

	var streamTraceparent string
	var gatewayTraceID string

	handler := HTTPMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gatewayTraceID = trace.SpanContextFromContext(r.Context()).TraceID().String()
		streamTraceparent, _ = InjectTraceFields(r.Context())
		w.WriteHeader(http.StatusAccepted)
	}))

	req := httptest.NewRequest(http.MethodPost, "/direct/v1/ingest/file", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Header().Get("X-Trace-Id") == "" || rec.Header().Get("X-Trace-Id") != gatewayTraceID {
		t.Fatalf("expected X-Trace-Id=%q, got %q", gatewayTraceID, rec.Header().Get("X-Trace-Id"))
	}
	if streamTraceparent == "" {
		t.Fatal("expected non-empty W3C traceparent injected for Valkey stream")
	}

	// Simulate worker extracting traceparent from Valkey Stream message
	workerCtx := ExtractTraceFields(context.Background(), streamTraceparent, "")
	workerCtx, workerSpan := Tracer().Start(workerCtx, "worker.process_batch")
	workerTraceID := trace.SpanContextFromContext(workerCtx).TraceID().String()
	if workerTraceID != gatewayTraceID {
		t.Fatalf("worker traceID %q != gateway traceID %q", workerTraceID, gatewayTraceID)
	}

	// Simulate outgoing gRPC unary interceptor propagating traceparent to Python metadata
	var outgoingTP string
	interceptor := UnaryClientInterceptor()
	err := interceptor(workerCtx, "/intel.v1.IntelligenceService/AnalyzeBatch", nil, nil, nil,
		func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
			md, ok := metadata.FromOutgoingContext(ctx)
			if !ok {
				t.Fatal("missing outgoing gRPC metadata")
			}
			vals := md.Get("traceparent")
			if len(vals) > 0 {
				outgoingTP = vals[0]
			}
			return nil
		},
	)
	workerSpan.End()
	if err != nil {
		t.Fatalf("interceptor error: %v", err)
	}
	if outgoingTP == "" {
		t.Fatal("expected traceparent in outgoing gRPC metadata")
	}
	// Verify gRPC metadata traceparent carries the exact same 32-hex traceID
	if len(outgoingTP) < 35 || outgoingTP[3:35] != gatewayTraceID {
		t.Fatalf("gRPC traceparent %q does not match gateway traceID %q", outgoingTP, gatewayTraceID)
	}
}
