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
	q := observability.Query{Query: g.Query("q"), Level: g.Query("level"), Service: g.Query("service"), TraceID: g.Query("trace_id")}
	for name, target := range map[string]*int{"limit": &q.Limit, "duration_minutes": &q.DurationMinutes, "output_rune_budget": &q.OutputRunes} {
		if raw := strings.TrimSpace(g.Query(name)); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil {
				httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
				return
			}
			*target = value
		}
	}
	q, err := q.Normalize()
	if err != nil {
		httpapi.Fail(g, httpapi.ErrInvalidArgument, nil)
		return
	}
	var result observability.LogsResult
	if c.sources != nil {
		result, err = c.sources.QueryLogs(g.Request.Context(), q)
	} else {
		var entries []observability.LogEntry
		entries, err = c.logs.Search(g.Request.Context(), q.Query, q.Level, q.Limit)
		result = observability.SummarizeLogs(entries, q.OutputRunes)
	}
	if err != nil {
		slog.ErrorContext(g.Request.Context(), "search runtime logs failed", "error", err)
		httpapi.Fail(g, httpapi.ErrDependencyUnavailable, nil)
		return
	}
	if result.Summary.Truncated {
		g.Header("X-Log-Truncated", "true")
	}
	httpapi.OK(g, "runtime logs loaded", result.Items)
}
