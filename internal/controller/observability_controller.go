package controller

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"pilot/internal/httpapi"
	"pilot/internal/observability"
)

type RuntimeLogSearcher interface {
	Search(ctx context.Context, query, level string, limit int) ([]observability.LogEntry, error)
}

type ObservabilityController struct {
	logs RuntimeLogSearcher
}

func NewObservabilityController(logs RuntimeLogSearcher) *ObservabilityController {
	return &ObservabilityController{logs: logs}
}

func (c *ObservabilityController) SearchLogs(g *gin.Context) {
	query := strings.TrimSpace(g.Query("q"))
	if len([]rune(query)) > 1000 {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}
	level := strings.ToUpper(strings.TrimSpace(g.Query("level")))
	if level != "" && level != "DEBUG" && level != "INFO" && level != "WARN" && level != "ERROR" {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}
	limit := 50
	if raw := strings.TrimSpace(g.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
			return
		}
		limit = parsed
	}
	entries, err := c.logs.Search(g.Request.Context(), query, level, limit)
	if err != nil {
		slog.ErrorContext(g.Request.Context(), "search runtime logs failed", "error", err)
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	httpapi.OK(g, "runtime logs loaded", entries)
}
