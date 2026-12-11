package controller

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"pilot/internal/ai/chat"
	"pilot/internal/httpapi"
)

const (
	maxChatBodyBytes   = 64 << 10
	maxIdentifierRunes = 128
	maxQueryRunes      = 8000
)

type ChatController struct {
	provider chat.Provider
	timeout  time.Duration
}

type ChatRequest struct {
	UserID    string `json:"user_id"`
	SessionID string `json:"session_id"`
	Query     string `json:"query"`
}

func NewChatController(provider chat.Provider, timeout time.Duration) *ChatController {
	return &ChatController{provider: provider, timeout: timeout}
}

func (c *ChatController) Chat(g *gin.Context) {
	req, ok := decodeChatRequest(g)
	if !ok {
		return
	}

	ctx := g.Request.Context()
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	slog.InfoContext(ctx, "chat request",
		"user_id", req.UserID,
		"session_id", req.SessionID,
		"query_length", len([]rune(req.Query)),
	)
	answer, err := c.provider.Generate(ctx, req.Query)
	if err != nil {
		slog.ErrorContext(ctx, "chat generation failed", "error", err)
		httpapi.Fail(g, httpapi.ErrUpstream, nil)
		return
	}

	httpapi.OK(g, "chat completed", answer)
}

func decodeChatRequest(c *gin.Context) (*ChatRequest, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxChatBodyBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()

	var req ChatRequest
	if err := decoder.Decode(&req); err != nil {
		httpapi.Fail(c, httpapi.ErrInvalidArgument, nil)
		return nil, false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		httpapi.Fail(c, httpapi.ErrInvalidArgument, nil)
		return nil, false
	}

	req.UserID = strings.TrimSpace(req.UserID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.Query = strings.TrimSpace(req.Query)
	if req.UserID == "" || len([]rune(req.UserID)) > maxIdentifierRunes ||
		req.SessionID == "" || len([]rune(req.SessionID)) > maxIdentifierRunes ||
		req.Query == "" || len([]rune(req.Query)) > maxQueryRunes {
		httpapi.Fail(c, httpapi.ErrInvalidArgument, nil)
		return nil, false
	}

	return &req, true
}
