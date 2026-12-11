package controller

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"pilot/internal/httpapi"
	"pilot/internal/knowledge"
)

const (
	maxKnowledgeBodyBytes   = 1 << 20
	maxDocumentTitleRunes   = 200
	maxDocumentContentRunes = 100000
	maxSearchQueryRunes     = 1000
)

type KnowledgeStore interface {
	Upsert(ctx context.Context, document knowledge.Document) (knowledge.Document, error)
	Search(ctx context.Context, query string, limit int) ([]knowledge.SearchResult, error)
	Delete(ctx context.Context, id string) (bool, error)
}

type KnowledgeController struct {
	store KnowledgeStore
}

type knowledgeDocumentRequest struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Content  string            `json:"content"`
	Source   string            `json:"source"`
	Metadata map[string]string `json:"metadata"`
}

func NewKnowledgeController(store KnowledgeStore) *KnowledgeController {
	return &KnowledgeController{store: store}
}

func (c *KnowledgeController) Upsert(g *gin.Context) {
	g.Request.Body = http.MaxBytesReader(g.Writer, g.Request.Body, maxKnowledgeBodyBytes)
	decoder := json.NewDecoder(g.Request.Body)
	decoder.DisallowUnknownFields()
	var req knowledgeDocumentRequest
	if err := decoder.Decode(&req); err != nil {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}

	req.ID = strings.TrimSpace(req.ID)
	req.Title = strings.TrimSpace(req.Title)
	req.Content = strings.TrimSpace(req.Content)
	req.Source = strings.TrimSpace(req.Source)
	if (req.ID != "" && !validIdentifier(req.ID)) || req.Title == "" || req.Content == "" ||
		len([]rune(req.Title)) > maxDocumentTitleRunes || len([]rune(req.Content)) > maxDocumentContentRunes {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}

	document, err := c.store.Upsert(g.Request.Context(), knowledge.Document{
		ID: req.ID, Title: req.Title, Content: req.Content, Source: req.Source, Metadata: req.Metadata,
	})
	if err != nil {
		slog.ErrorContext(g.Request.Context(), "index knowledge document failed", "error", err)
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	httpapi.OK(g, "knowledge document indexed", document)
}

func (c *KnowledgeController) Search(g *gin.Context) {
	query := strings.TrimSpace(g.Query("q"))
	if query == "" || len([]rune(query)) > maxSearchQueryRunes {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}
	limit := 10
	if raw := strings.TrimSpace(g.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 50 {
			httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
			return
		}
		limit = parsed
	}
	results, err := c.store.Search(g.Request.Context(), query, limit)
	if err != nil {
		slog.ErrorContext(g.Request.Context(), "search knowledge documents failed", "error", err)
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	httpapi.OK(g, "knowledge search completed", results)
}

func (c *KnowledgeController) Delete(g *gin.Context) {
	id := strings.TrimSpace(g.Param("id"))
	if !validIdentifier(id) {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}
	deleted, err := c.store.Delete(g.Request.Context(), id)
	if err != nil {
		slog.ErrorContext(g.Request.Context(), "delete knowledge document failed", "error", err)
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	if !deleted {
		httpapi.Fail(g, httpapi.ErrNotFound, nil)
		return
	}
	httpapi.OK(g, "knowledge document deleted", nil)
}
