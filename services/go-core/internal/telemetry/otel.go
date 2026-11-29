// Package telemetry provides optional, zero-overhead OpenTelemetry tracing across
// HTTP -> Valkey Streams -> Go Worker -> Python gRPC metadata.
// When OTEL_EXPORTER_OTLP_ENDPOINT is unset, tracing stays completely Noop (0 MB overhead).
package telemetry

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

const tracerName = "recallvault/go-core"

var enabled atomic.Bool

// IsEnabled reports whether OTLP trace export is currently active.
func IsEnabled() bool {
	return enabled.Load()
}

// Tracer returns the package tracer (noop when OTEL_EXPORTER_OTLP_ENDPOINT is unset).
func Tracer() trace.Tracer {
	return otel.Tracer(tracerName)
}

// Init configures OpenTelemetry OTLP/HTTP export when endpoint is non-empty.
// When endpoint is empty, it leaves a Noop TracerProvider active so default 2C4G
// deployments incur zero memory or goroutine overhead.
func Init(ctx context.Context, serviceName, endpoint string) (shutdown func(context.Context) error, active bool, err error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		enabled.Store(false)
		otel.SetTracerProvider(noop.NewTracerProvider())
		return func(context.Context) error { return nil }, false, nil
	}

	opts := []otlptracehttp.Option{}
	if strings.HasPrefix(endpoint, "http://") || strings.HasPrefix(endpoint, "https://") {
		tracesURL := strings.TrimRight(endpoint, "/")
		if !strings.HasSuffix(tracesURL, "/v1/traces") {
			tracesURL += "/v1/traces"
		}
		opts = append(opts, otlptracehttp.WithEndpointURL(tracesURL))
	} else {
		opts = append(opts, otlptracehttp.WithEndpoint(endpoint), otlptracehttp.WithInsecure())
	}

	exporter, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, false, err
	}

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(serviceName),
		),
	)
	if err != nil {
		return nil, false, err
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)
	enabled.Store(true)

	return func(shutdownCtx context.Context) error {
		enabled.Store(false)
		return tp.Shutdown(shutdownCtx)
	}, true, nil
}

// InjectTraceFields returns W3C traceparent/tracestate fields from ctx for embedding in Valkey Streams messages.
func InjectTraceFields(ctx context.Context) (traceparent, tracestate string) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return "", ""
	}
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	return carrier["traceparent"], carrier["tracestate"]
}

// ExtractTraceFields restores W3C trace context from Valkey Streams message fields into ctx.
func ExtractTraceFields(ctx context.Context, traceparent, tracestate string) context.Context {
	if traceparent == "" {
		return ctx
	}
	carrier := propagation.MapCarrier{
		"traceparent": traceparent,
	}
	if tracestate != "" {
		carrier["tracestate"] = tracestate
	}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

// UnaryClientInterceptor propagates W3C traceparent/tracestate into outgoing Python gRPC metadata
// and records a client span when tracing is enabled.
func UnaryClientInterceptor() grpc.UnaryClientInterceptor {
	return func(
		ctx context.Context,
		method string,
		req, reply any,
		cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker,
		opts ...grpc.CallOption,
	) error {
		if !IsEnabled() && !trace.SpanContextFromContext(ctx).IsValid() {
			return invoker(ctx, method, req, reply, cc, opts...)
		}

		var span trace.Span
		if IsEnabled() {
			ctx, span = Tracer().Start(ctx, "grpc.client "+method,
				trace.WithSpanKind(trace.SpanKindClient),
				trace.WithAttributes(
					attribute.String("rpc.system", "grpc"),
					attribute.String("rpc.method", method),
				),
			)
			defer span.End()
		}

		carrier := propagation.MapCarrier{}
		otel.GetTextMapPropagator().Inject(ctx, carrier)
		if tp := carrier["traceparent"]; tp != "" {
			md, ok := metadata.FromOutgoingContext(ctx)
			if ok {
				md = md.Copy()
			} else {
				md = metadata.New(nil)
			}
			md.Set("traceparent", tp)
			if ts := carrier["tracestate"]; ts != "" {
				md.Set("tracestate", ts)
			}
			ctx = metadata.NewOutgoingContext(ctx, md)
		}

		err := invoker(ctx, method, req, reply, cc, opts...)
		if span != nil && err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		return err
	}
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCaptureWriter) Flush() {
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (w *statusCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// HTTPMiddleware extracts incoming W3C traceparent headers and wraps requests in a server span
// ONLY when OTLP tracing is enabled (zero overhead passthrough otherwise).
func HTTPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsEnabled() {
			next.ServeHTTP(w, r)
			return
		}
		// Never span long-lived SSE connections as a single endless trace
		if strings.HasSuffix(r.URL.Path, "/events/stream") {
			next.ServeHTTP(w, r)
			return
		}

		ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := Tracer().Start(ctx, r.Method+" "+r.URL.Path,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.method", r.Method),
				attribute.String("url.path", r.URL.Path),
			),
		)
		defer span.End()

		if sc := span.SpanContext(); sc.IsValid() {
			w.Header().Set("X-Trace-Id", sc.TraceID().String())
		}

		sw := &statusCaptureWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r.WithContext(ctx))

		span.SetAttributes(attribute.Int("http.response.status_code", sw.status))
		if sw.status >= 500 {
			span.SetStatus(codes.Error, http.StatusText(sw.status))
		}
	})
}
