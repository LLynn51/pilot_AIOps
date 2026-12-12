package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"pilot/internal/observability"
)

type partialSources struct{ allFail bool }

func (s partialSources) Alerts(context.Context, observability.Query) ([]observability.Alert, error) {
	return nil, errors.New("private upstream body")
}
func (s partialSources) Metrics(context.Context, observability.Query) ([]observability.MetricPoint, error) {
	if s.allFail {
		return nil, errors.New("offline")
	}
	return []observability.MetricPoint{}, nil
}
func (s partialSources) Traces(context.Context, observability.Query) ([]observability.TraceSpan, error) {
	return nil, errors.New("offline")
}
func (s partialSources) QueryLogs(context.Context, observability.Query) (observability.LogsResult, error) {
	return observability.LogsResult{}, errors.New("offline")
}

func TestOverviewPartialFailureIsVisibleAndTotalFailureIs503(t *testing.T) {
	for _, allFail := range []bool{false, true} {
		c := NewObservabilityController(stubLogSearcher{}, partialSources{allFail})
		router := gin.New()
		router.POST("/overview", c.Overview)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("POST", "/overview", strings.NewReader(`{"duration_minutes":120}`)))
		want := 200
		if allFail {
			want = 503
		}
		if rec.Code != want || strings.Contains(rec.Body.String(), "private upstream") {
			t.Fatalf("response %d %s", rec.Code, rec.Body.String())
		}
		if !allFail && !strings.Contains(rec.Body.String(), `"degraded":true`) {
			t.Fatal("partial source failure hidden")
		}
	}
}

func TestObservationHTTPRejectsInvalidBudgetsAndTrailingJSON(t *testing.T) {
	c := NewObservabilityController(stubLogSearcher{}, partialSources{})
	router := gin.New()
	router.POST("/logs", c.Logs)
	router.POST("/traces", c.Traces)
	for _, body := range []string{`{"duration_minutes":1441}`, `{"unknown":true}`, `{} {}`, `{"output_rune_budget":1}`} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("POST", "/logs", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("accepted %s: %d", body, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest("POST", "/traces", strings.NewReader(`{}`)))
	if rec.Code != 400 {
		t.Fatal("missing Trace ID accepted")
	}
}
