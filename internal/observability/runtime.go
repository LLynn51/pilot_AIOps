package observability

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"pilot/internal/config"
)

type Runtime struct {
	ai             *aiMetrics
	registry       *prometheus.Registry
	tracerProvider *sdktrace.TracerProvider
	httpRequests   *prometheus.CounterVec
	httpDuration   *prometheus.HistogramVec
	chatRequests   *prometheus.CounterVec
	chatDuration   prometheus.Histogram
}

func New(ctx context.Context, cfg config.ObservabilityConfig) (*Runtime, error) {
	options := []otlptracehttp.Option{otlptracehttp.WithEndpoint(cfg.OTLPEndpoint)}
	if cfg.OTLPInsecure {
		options = append(options, otlptracehttp.WithInsecure())
	}
	exporter, err := otlptracehttp.New(ctx, options...)
	if err != nil {
		return nil, fmt.Errorf("create OTLP trace exporter: %w", err)
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithSampler(sdktrace.TraceIDRatioBased(cfg.TraceSampleRatio)),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", cfg.ServiceName))),
	)
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))

	runtime := newMetricsRuntime()
	runtime.tracerProvider = provider
	return runtime, nil
}

func newMetricsRuntime() *Runtime {
	runtime := &Runtime{
		registry: prometheus.NewRegistry(),
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "pilot", Subsystem: "http", Name: "requests_total",
			Help: "Total number of HTTP requests handled by Pilot.",
		}, []string{"method", "route", "status"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: "pilot", Subsystem: "http", Name: "request_duration_seconds",
			Help:    "HTTP request duration in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
		chatRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "pilot", Subsystem: "chat", Name: "requests_total",
			Help: "Total number of synchronous Agent executions; see pilot_llm_requests_total for model calls.",
		}, []string{"status"}),
		chatDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: "pilot", Subsystem: "chat", Name: "request_duration_seconds",
			Help:    "Synchronous Agent execution duration in seconds.",
			Buckets: prometheus.DefBuckets,
		}),
	}
	runtime.registry.MustRegister(
		prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}),
		runtime.httpRequests, runtime.httpDuration, runtime.chatRequests, runtime.chatDuration,
	)
	runtime.initAI()
	return runtime
}

func (r *Runtime) MetricsHandler() http.Handler {
	return promhttp.HandlerFor(r.registry, promhttp.HandlerOpts{})
}

func (r *Runtime) HTTPMiddleware() gin.HandlerFunc {
	tracer := otel.Tracer("pilot/http")
	return func(c *gin.Context) {
		started := time.Now()
		parent := otel.GetTextMapPropagator().Extract(c.Request.Context(), propagation.HeaderCarrier(c.Request.Header))
		ctx, span := tracer.Start(parent, c.Request.Method+" "+c.Request.URL.Path,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(attribute.String("http.request.method", c.Request.Method)),
		)
		defer span.End()
		c.Request = c.Request.WithContext(ctx)
		if span.SpanContext().IsValid() {
			c.Header("X-Trace-ID", span.SpanContext().TraceID().String())
		}

		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		status := c.Writer.Status()
		span.SetAttributes(
			attribute.String("http.route", route),
			attribute.Int("http.response.status_code", status),
		)
		if status >= http.StatusInternalServerError {
			span.SetStatus(codes.Error, http.StatusText(status))
		}
		r.httpRequests.WithLabelValues(c.Request.Method, route, strconv.Itoa(status)).Inc()
		r.httpDuration.WithLabelValues(c.Request.Method, route).Observe(time.Since(started).Seconds())
	}
}

func (r *Runtime) Shutdown(ctx context.Context) error {
	if r.tracerProvider == nil {
		return nil
	}
	return r.tracerProvider.Shutdown(ctx)
}
