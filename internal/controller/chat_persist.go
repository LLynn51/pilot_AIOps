package controller

import (
	"context"
	"log/slog"

	"pilot/pkg/types"
)

// persistTurn records an already-generated response. Storage failures are
// observable but do not replace a valid model response with an unrelated 5xx.
func (c *ChatController) persistTurn(ctx context.Context, userID, sessionID, query, answer string) {
	if c.shortTerm != nil {
		for _, message := range []types.ChatMessage{
			{Role: "user", Content: query},
			{Role: "assistant", Content: answer},
		} {
			if err := c.shortTerm.SaveMessage(ctx, userID, sessionID, message); err != nil {
				slog.WarnContext(ctx, "save short-term message failed", "error", err,
					"user_id", userID, "session_id", sessionID, "role", message.Role)
			}
		}
	}
	if c.history != nil {
		for _, message := range []types.ChatMessage{
			{Role: "user", Content: query},
			{Role: "assistant", Content: answer},
		} {
			if err := c.history.SaveMessage(ctx, userID, sessionID, message.Role, message.Content); err != nil {
				slog.WarnContext(ctx, "save mysql history failed", "error", err,
					"user_id", userID, "session_id", sessionID, "role", message.Role)
			}
		}
	}
}
