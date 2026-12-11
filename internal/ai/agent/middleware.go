package agent

import (
	"context"
	"log/slog"
	"time"

	"github.com/cloudwego/eino/compose"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

func toolObservationMiddleware() compose.ToolMiddleware {
	return compose.ToolMiddleware{
		Invokable: func(next compose.InvokableToolEndpoint) compose.InvokableToolEndpoint {
			return func(ctx context.Context, input *compose.ToolInput) (*compose.ToolOutput, error) {
				started := time.Now()
				ctx, span := otel.Tracer("pilot/agent").Start(ctx, "tool."+input.Name,
					trace.WithSpanKind(trace.SpanKindInternal),
					trace.WithAttributes(attribute.String("gen_ai.tool.name", input.Name)),
				)
				defer span.End()
				slog.InfoContext(ctx, "agent tool started", "tool", input.Name, "call_id", input.CallID)
				output, err := next(ctx, input)
				if err != nil {
					span.RecordError(err)
					span.SetStatus(codes.Error, "tool call failed")
					slog.ErrorContext(ctx, "agent tool failed", "tool", input.Name, "call_id", input.CallID,
						"duration_ms", time.Since(started).Milliseconds(), "error", err)
					return nil, err
				}
				span.SetAttributes(attribute.Int("gen_ai.tool.result_length", len(output.Result)))
				slog.InfoContext(ctx, "agent tool completed", "tool", input.Name, "call_id", input.CallID,
					"duration_ms", time.Since(started).Milliseconds())
				return output, nil
			}
		},
	}
}
