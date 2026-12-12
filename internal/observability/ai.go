package observability

import (
	"context"
	"sync"
	"time"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	callbackutils "github.com/cloudwego/eino/utils/callbacks"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type aiMetrics struct {
	llmRequests, toolCalls, embeddingRequests, ragRequests, llmTokens *prometheus.CounterVec
	llmDuration, toolDuration, embeddingDuration, ragDuration         *prometheus.HistogramVec
	ragResults                                                        prometheus.Histogram
	install                                                           sync.Once
}

func (r *Runtime) initAI() {
	counter := func(name, help string, labels ...string) *prometheus.CounterVec {
		c := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "pilot_" + name, Help: help}, labels)
		r.registry.MustRegister(c)
		return c
	}
	histogram := func(name, help string, labels ...string) *prometheus.HistogramVec {
		h := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "pilot_" + name, Help: help, Buckets: prometheus.DefBuckets}, labels)
		r.registry.MustRegister(h)
		return h
	}
	r.ai = &aiMetrics{
		llmRequests:       counter("llm_requests_total", "Actual model calls within Agent and reranker.", "model", "status"),
		llmTokens:         counter("llm_tokens_total", "Provider reported input/output tokens.", "model", "kind"),
		llmDuration:       histogram("llm_request_duration_seconds", "Actual model call duration.", "model"),
		toolCalls:         counter("tool_calls_total", "Actual Eino tool calls.", "tool", "status"),
		toolDuration:      histogram("tool_call_duration_seconds", "Eino tool call duration.", "tool"),
		embeddingRequests: counter("embedding_requests_total", "Embedding HTTP requests.", "model", "status"),
		embeddingDuration: histogram("embedding_request_duration_seconds", "Embedding request duration.", "model"),
		ragRequests:       counter("rag_requests_total", "RAG searches including explicit degradation.", "status"),
		ragDuration:       histogram("rag_request_duration_seconds", "RAG search duration.", "status"),
		ragResults:        prometheus.NewHistogram(prometheus.HistogramOpts{Name: "pilot_rag_results", Help: "Number of returned chunks.", Buckets: []float64{0, 1, 2, 5, 10, 20, 50}}),
	}
	r.registry.MustRegister(r.ai.ragResults)
}
func status(err error) string {
	if err != nil {
		return "error"
	}
	return "success"
}
func (r *Runtime) RecordEmbedding(model string, duration time.Duration, err error) {
	r.ai.embeddingRequests.WithLabelValues(model, status(err)).Inc()
	r.ai.embeddingDuration.WithLabelValues(model).Observe(duration.Seconds())
}
func (r *Runtime) RecordRAG(outcome string, duration time.Duration, count int) {
	r.ai.ragRequests.WithLabelValues(outcome).Inc()
	r.ai.ragDuration.WithLabelValues(outcome).Observe(duration.Seconds())
	r.ai.ragResults.Observe(float64(count))
}

type aiStateKey struct{}
type aiState struct {
	name, kind string
	started    time.Time
	span       trace.Span
}

func (r *Runtime) aiHandler() callbacks.Handler {
	start := func(ctx context.Context, kind, name string) context.Context {
		if name == "" {
			name = "unknown"
		}
		ctx, span := otel.Tracer("pilot/eino").Start(ctx, kind+" "+name)
		span.SetAttributes(attribute.String("gen_ai.operation.name", kind))
		if kind == "chat" {
			span.SetAttributes(attribute.String("gen_ai.request.model", name))
		} else {
			span.SetAttributes(attribute.String("gen_ai.tool.name", name))
		}
		return context.WithValue(ctx, aiStateKey{}, aiState{name, kind, time.Now(), span})
	}
	finish := func(ctx context.Context, output *model.CallbackOutput, err error) context.Context {
		state, ok := ctx.Value(aiStateKey{}).(aiState)
		if !ok {
			return ctx
		}
		defer state.span.End()
		if err != nil {
			state.span.SetStatus(codes.Error, "AI component invocation failed")
		}
		if state.kind == "chat" {
			r.ai.llmRequests.WithLabelValues(state.name, status(err)).Inc()
			r.ai.llmDuration.WithLabelValues(state.name).Observe(time.Since(state.started).Seconds())
			if output != nil && output.TokenUsage != nil {
				usage := output.TokenUsage
				r.ai.llmTokens.WithLabelValues(state.name, "input").Add(float64(max(0, usage.PromptTokens)))
				r.ai.llmTokens.WithLabelValues(state.name, "output").Add(float64(max(0, usage.CompletionTokens)))
				state.span.SetAttributes(attribute.Int("gen_ai.usage.input_tokens", usage.PromptTokens), attribute.Int("gen_ai.usage.output_tokens", usage.CompletionTokens))
			}
		} else {
			r.ai.toolCalls.WithLabelValues(state.name, status(err)).Inc()
			r.ai.toolDuration.WithLabelValues(state.name).Observe(time.Since(state.started).Seconds())
		}
		return ctx
	}
	return callbackutils.NewHandlerHelper().ChatModel(&callbackutils.ModelCallbackHandler{
		OnStart: func(ctx context.Context, _ *callbacks.RunInfo, input *model.CallbackInput) context.Context {
			name := "unknown"
			if input != nil && input.Config != nil {
				name = input.Config.Model
			}
			return start(ctx, "chat", name)
		},
		OnEnd: func(ctx context.Context, _ *callbacks.RunInfo, output *model.CallbackOutput) context.Context {
			return finish(ctx, output, nil)
		},
		OnError: func(ctx context.Context, _ *callbacks.RunInfo, err error) context.Context {
			return finish(ctx, nil, err)
		},
	}).Tool(&callbackutils.ToolCallbackHandler{
		OnStart: func(ctx context.Context, info *callbacks.RunInfo, _ *tool.CallbackInput) context.Context {
			name := "unknown"
			if info != nil {
				if info.Name != "" {
					name = info.Name
				} else if info.Type != "" {
					name = info.Type
				}
			}
			return start(ctx, "execute_tool", name)
		},
		OnEnd: func(ctx context.Context, _ *callbacks.RunInfo, _ *tool.CallbackOutput) context.Context {
			return finish(ctx, nil, nil)
		},
		OnError: func(ctx context.Context, _ *callbacks.RunInfo, err error) context.Context {
			return finish(ctx, nil, err)
		},
	}).Handler()
}

// InstallEinoCallbacks must be called during startup, before any model or tool invocation.
func (r *Runtime) InstallEinoCallbacks() {
	r.ai.install.Do(func() { callbacks.AppendGlobalHandlers(r.aiHandler()) })
}
