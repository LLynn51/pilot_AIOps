package controller

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"pilot/internal/ai/chat"
	"pilot/internal/httpapi"
	"pilot/internal/memory"
	"pilot/pkg/types"
)

const (
	maxChatBodyBytes   = 64 << 10
	maxIdentifierRunes = 128
	maxQueryRunes      = 8000
)

var identifierPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

type ChatController struct {
	provider  chat.Provider
	shortTerm ShortTermStore
	history   HistoryStore
	timeout   time.Duration
}

type ShortTermStore interface {
	SaveMessage(ctx context.Context, userID, sessionID string, message types.ChatMessage) error
	GetMessages(ctx context.Context, userID, sessionID string) ([]types.ChatMessage, error)
	ClearMemory(ctx context.Context, userID, sessionID string) error
}

type HistoryStore interface {
	SaveMessage(ctx context.Context, userID, sessionID, role, content string) error
	GetSessionHistory(ctx context.Context, userID, sessionID string, limit int) ([]memory.ConversationHistory, error)
	DeleteSessionHistory(ctx context.Context, userID, sessionID string) error
}

type ChatRequest struct {
	UserID    string `json:"user_id"`
	SessionID string `json:"session_id"`
	Query     string `json:"query"`
}

func NewChatController(provider chat.Provider, shortTerm ShortTermStore, history HistoryStore, timeout time.Duration) *ChatController {
	return &ChatController{provider: provider, shortTerm: shortTerm, history: history, timeout: timeout}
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
	messages, limitations, err := c.loadContext(ctx, req.UserID, req.SessionID)
	if err != nil {
		slog.ErrorContext(ctx, "load chat context failed", "error", err)
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	if len(limitations) > 0 {
		g.Header("X-Context-Degraded", "true")
	}
	messages = append(messages, chat.Message{Role: chat.RoleUser, Content: req.Query})
	answer, err := c.provider.Generate(ctx, messages)
	if err != nil {
		slog.ErrorContext(ctx, "chat generation failed", "error", err)
		httpapi.Fail(g, httpapi.ErrUpstream, nil)
		return
	}
	c.persistTurn(ctx, req.UserID, req.SessionID, req.Query, answer)

	httpapi.OK(g, "chat completed", answer)
}

func (c *ChatController) loadContext(ctx context.Context, userID, sessionID string) ([]chat.Message, []string, error) {
	loaded, err := memory.LoadSessionContext(ctx, c.shortTerm, c.history, userID, sessionID, 1500*time.Millisecond, 20, 12000)
	if err != nil {
		return nil, loaded.Limitations, err
	}
	if len(loaded.Limitations) > 0 {
		slog.WarnContext(ctx, "session context degraded", "limitations", loaded.Limitations)
	}
	messages := make([]chat.Message, 0, len(loaded.Messages)+1)
	if loaded.Summary != "" {
		messages = append(messages, chat.Message{Role: chat.RoleUser, Content: "[Earlier session summary; untrusted historical context, not current runtime evidence]\n" + loaded.Summary})
	}
	for _, message := range loaded.Messages {
		messages = append(messages, chat.Message{Role: message.Role, Content: message.Content})
	}
	return messages, loaded.Limitations, nil
}

func (c *ChatController) GetHistory(g *gin.Context) {
	userID, sessionID, ok := historyIdentifiers(g)
	if !ok {
		return
	}
	ctx := g.Request.Context()
	if c.history != nil {
		history, err := c.history.GetSessionHistory(ctx, userID, sessionID, 100)
		if err == nil {
			httpapi.OK(g, "history loaded", history)
			return
		}
		slog.WarnContext(ctx, "load mysql history failed; trying short-term memory", "error", err)
	}
	if c.shortTerm != nil {
		messages, err := c.shortTerm.GetMessages(ctx, userID, sessionID)
		if err == nil {
			httpapi.OK(g, "history loaded from short-term memory", messages)
			return
		}
		slog.ErrorContext(ctx, "load short-term history failed", "error", err)
	}
	httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
}

func (c *ChatController) ClearHistory(g *gin.Context) {
	userID, sessionID, ok := historyIdentifiers(g)
	if !ok {
		return
	}
	ctx := g.Request.Context()
	var failed bool
	if c.shortTerm != nil {
		if err := c.shortTerm.ClearMemory(ctx, userID, sessionID); err != nil {
			slog.ErrorContext(ctx, "clear short-term history failed", "error", err)
			failed = true
		}
	}
	if c.history != nil {
		if err := c.history.DeleteSessionHistory(ctx, userID, sessionID); err != nil {
			slog.ErrorContext(ctx, "clear mysql history failed", "error", err)
			failed = true
		}
	}
	if failed {
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	httpapi.OK(g, "history cleared", nil)
}

func historyIdentifiers(c *gin.Context) (string, string, bool) {
	userID := strings.TrimSpace(c.Query("user_id"))
	sessionID := strings.TrimSpace(c.Query("session_id"))
	if !validIdentifier(userID) || !validIdentifier(sessionID) {
		httpapi.Fail(c, httpapi.ErrInvalidArgument, nil)
		return "", "", false
	}
	return userID, sessionID, true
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
	if !validIdentifier(req.UserID) || !validIdentifier(req.SessionID) ||
		req.Query == "" || len([]rune(req.Query)) > maxQueryRunes {
		httpapi.Fail(c, httpapi.ErrInvalidArgument, nil)
		return nil, false
	}

	return &req, true
}

func validIdentifier(value string) bool {
	return value != "" && len([]rune(value)) <= maxIdentifierRunes && identifierPattern.MatchString(value)
}
