package agent

import (
	"context"
	"github.com/cloudwego/eino/compose"
	"log/slog"
	"time"
)

// Eino callbacks own tool spans/metrics. This middleware adds structured lifecycle logs only.
func toolObservationMiddleware() compose.ToolMiddleware {
	return compose.ToolMiddleware{Invokable: func(next compose.InvokableToolEndpoint) compose.InvokableToolEndpoint {
		return func(ctx context.Context, input *compose.ToolInput) (*compose.ToolOutput, error) {
			started := time.Now()
			slog.InfoContext(ctx, "agent tool started", "tool", input.Name, "call_id", input.CallID)
			output, err := next(ctx, input)
			if err != nil {
				slog.ErrorContext(ctx, "agent tool failed", "tool", input.Name, "call_id", input.CallID, "duration_ms", time.Since(started).Milliseconds(), "error", err)
				return nil, err
			}
			slog.InfoContext(ctx, "agent tool completed", "tool", input.Name, "call_id", input.CallID, "duration_ms", time.Since(started).Milliseconds())
			return output, nil
		}
	}}
}
