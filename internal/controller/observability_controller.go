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
	"pilot/internal/observability"
)

type RuntimeLogSearcher interface {
	Search(ctx context.Context, query, level string, limit int) ([]observability.LogEntry, error)
}

type ObservabilityController struct {
	logs    RuntimeLogSearcher
	sources ObservabilitySource
}

type ObservabilitySource interface {
	Alerts(context.Context, observability.Query) ([]observability.Alert, error)
	Metrics(context.Context, observability.Query) ([]observability.MetricPoint, error)
	Traces(context.Context, observability.Query) ([]observability.TraceSpan, error)
	QueryLogs(context.Context, observability.Query) (observability.LogsResult, error)
}

func NewObservabilityController(logs RuntimeLogSearcher, sources ...ObservabilitySource) *ObservabilityController {
	c := &ObservabilityController{logs: logs}
	if len(sources) > 0 {
		c.sources = sources[0]
	}
	return c
}

func decodeObservation(g *gin.Context) (observability.Query, bool) {
	g.Request.Body = http.MaxBytesReader(g.Writer, g.Request.Body, 16<<10)
	d := json.NewDecoder(g.Request.Body)
	d.DisallowUnknownFields()
	var q observability.Query
	if err := d.Decode(&q); err != nil {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return q, false
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return q, false
	}
	q, err := q.Normalize()
	if err != nil {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return q, false
	}
	return q, true
}

func (c *ObservabilityController) serve(g *gin.Context, fn func(context.Context, observability.Query) (any, error), trace bool) {
	q, ok := decodeObservation(g)
	if !ok {
		return
	}
	if trace && q.TraceID == "" {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}
	if c.sources == nil {
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	data, err := fn(g.Request.Context(), q)
	if err != nil {
		slog.WarnContext(g.Request.Context(), "observability query failed")
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	httpapi.OK(g, "observability query completed", data)
}
func (c *ObservabilityController) Alerts(g *gin.Context) {
	c.serve(g, func(ctx context.Context, q observability.Query) (any, error) { return c.sources.Alerts(ctx, q) }, false)
}
func (c *ObservabilityController) Metrics(g *gin.Context) {
	c.serve(g, func(ctx context.Context, q observability.Query) (any, error) {
		items, err := c.sources.Metrics(ctx, q)
		return map[string]any{"items": items, "summary": observability.MetricSummary(items)}, err
	}, false)
}
func (c *ObservabilityController) Traces(g *gin.Context) {
	c.serve(g, func(ctx context.Context, q observability.Query) (any, error) { return c.sources.Traces(ctx, q) }, true)
}
func (c *ObservabilityController) Logs(g *gin.Context) {
	c.serve(g, func(ctx context.Context, q observability.Query) (any, error) { return c.sources.QueryLogs(ctx, q) }, false)
}

func (c *ObservabilityController) Overview(g *gin.Context) {
	q, ok := decodeObservation(g)
	if !ok {
		return
	}
	if c.sources == nil {
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	type result struct {
		name string
		data any
		err  error
	}
	out := make(chan result, 3)
	ctx := g.Request.Context()
	go func() { v, e := c.sources.Alerts(ctx, q); out <- result{"alerts", v, e} }()
	go func() { v, e := c.sources.Metrics(ctx, q); out <- result{"metrics", v, e} }()
	go func() {
		logsQuery := q
		logsQuery.Query = ""
		v, e := c.sources.QueryLogs(ctx, logsQuery)
		out <- result{"logs", v, e}
	}()
	data := map[string]any{}
	limitations := make([]string, 0)
	for range 3 {
		r := <-out
		if r.err != nil {
			limitations = append(limitations, r.name+" unavailable")
		} else {
			data[r.name] = r.data
		}
	}
	if len(limitations) == 3 {
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	data["limitations"] = limitations
	data["degraded"] = len(limitations) > 0
	httpapi.OK(g, "observability overview", data)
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
