package observability

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"pilot/internal/ai/chat"
)

type chatProvider struct {
	next    chat.Provider
	runtime *Runtime
	model   string
}

func (r *Runtime) WrapChatProvider(next chat.Provider, model string) chat.Provider {
	return &chatProvider{next: next, runtime: r, model: model}
}

func (p *chatProvider) Generate(ctx context.Context, messages []chat.Message) (string, error) {
	started := time.Now()
	ctx, span := otel.Tracer("pilot/chat").Start(ctx, "agent.generate",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("gen_ai.operation.name", "invoke_agent"),
			attribute.String("gen_ai.agent.name", "pilot"),
			attribute.String("gen_ai.request.model", p.model),
			attribute.Int("gen_ai.request.message_count", len(messages)),
		),
	)
	defer span.End()
	answer, err := p.next.Generate(ctx, messages)
	p.runtime.chatDuration.Observe(time.Since(started).Seconds())
	if err != nil {
		p.runtime.chatRequests.WithLabelValues("error").Inc()
		span.SetStatus(codes.Error, "chat generation failed")
		return "", err
	}
	p.runtime.chatRequests.WithLabelValues("success").Inc()
	span.SetAttributes(attribute.Int("gen_ai.response.length", len([]rune(answer))))
	return answer, nil
}
