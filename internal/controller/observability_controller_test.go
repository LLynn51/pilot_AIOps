package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"pilot/internal/observability"
)

type stubLogSearcher struct {
	entries []observability.LogEntry
}

func (s stubLogSearcher) Search(context.Context, string, string, int) ([]observability.LogEntry, error) {
	return s.entries, nil
}

func TestSearchRuntimeLogs(t *testing.T) {
	controller := NewObservabilityController(stubLogSearcher{entries: []observability.LogEntry{{
		Timestamp: time.Now(), Level: "ERROR", Message: "dependency failed", TraceID: "trace-1",
	}}})
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.GET("/logs", controller.SearchLogs)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/logs?q=dependency&level=ERROR&limit=20", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "trace-1") {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
}

func TestSearchRuntimeLogsRejectsUnknownLevel(t *testing.T) {
	controller := NewObservabilityController(stubLogSearcher{})
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.GET("/logs", controller.SearchLogs)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/logs?level=FATAL", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
}
