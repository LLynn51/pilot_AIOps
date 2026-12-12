package observability

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pilot/internal/config"
)

func TestSourcesParseMetricsAlertsAndJaegerUnits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/query_range":
			if r.URL.Query().Get("query") != "up" || r.URL.Query().Get("step") == "" {
				t.Error("missing PromQL/window")
			}
			w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"service":"pilot-api"},"values":[[1700000000.125,"1"],[1700000001,"NaN"],[1700000002,"+Inf"]]}]}}`))
		case "/api/v1/alerts":
			w.Write([]byte(`{"status":"success","data":{"alerts":[{"labels":{"alertname":"down","service":"pilot-api","severity":"critical"},"state":"firing","activeAt":"2026-01-01T00:00:00Z"},{"labels":{"service":"other"},"state":"pending"}]}}`))
		default:
			w.Write([]byte(`{"data":[{"processes":{"p":{"serviceName":"pilot-api"}},"spans":[{"traceID":"1234567890abcdef","spanID":"a","processID":"p","operationName":"http","startTime":1700000000123456,"duration":1234,"references":[{"refType":"CHILD_OF","spanID":"parent"},{"refType":"FOLLOWS_FROM","spanID":"wrong"}]}]}]}`))
		}
	}))
	defer server.Close()
	sources := NewSources(config.ObservabilityConfig{PrometheusURL: server.URL, JaegerURL: server.URL}, nil)
	metrics, err := sources.Metrics(context.Background(), Query{})
	if err != nil || len(metrics) != 3 || metrics[0].Value == nil || metrics[1].Value != nil || metrics[2].Special != "+Inf" {
		t.Fatalf("metrics: %+v %v", metrics, err)
	}
	if metrics[0].Timestamp.Nanosecond() != 125000000 {
		t.Fatal("fractional metric timestamp lost")
	}
	alerts, err := sources.Alerts(context.Background(), Query{Service: "pilot-api", Status: "firing"})
	if err != nil || len(alerts) != 1 {
		t.Fatalf("alerts %+v %v", alerts, err)
	}
	spans, err := sources.Traces(context.Background(), Query{TraceID: "1234567890abcdef"})
	if err != nil || len(spans) != 1 || spans[0].StartTime.UnixMicro() != 1700000000123456 || spans[0].ParentID != "parent" || spans[0].DurationUS != 1234 {
		t.Fatalf("trace %+v %v", spans, err)
	}
}

func TestSourceFailuresAreVisibleAndBounded(t *testing.T) {
	for _, body := range []string{`{"status":"error"}`, `{"status":"success","data":{"resultType":"vector"}}`, strings.Repeat("x", (8<<20)+1)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		_, err := NewSources(config.ObservabilityConfig{PrometheusURL: server.URL}, nil).Metrics(context.Background(), Query{})
		server.Close()
		if err == nil {
			t.Fatal("invalid/oversize source accepted")
		}
	}
}

func TestQueryValidationAndLogOutputBudget(t *testing.T) {
	for _, q := range []Query{{DurationMinutes: -1}, {DurationMinutes: 1441}, {Limit: 501}, {OutputRunes: 1}, {TraceID: "../../other"}, {TraceID: "0000000000000000"}, {Level: "unknown"}, {Status: "resolved"}} {
		if _, err := q.Normalize(); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
	q, err := (Query{Level: "warning"}).Normalize()
	if err != nil || q.Level != "WARN" {
		t.Fatal("alias mismatch")
	}
	entries := []LogEntry{{Timestamp: time.Now(), Level: "INFO", Message: "small"}, {Level: "ERROR", Message: "小", Attributes: map[string]any{"large": strings.Repeat("汉", 5000)}}}
	result := SummarizeLogs(entries, 256)
	if len(result.Items) != 1 || !result.Summary.Truncated || result.Summary.Omitted != 1 || result.Summary.Levels["ERROR"] != 1 {
		t.Fatalf("budget %+v", result)
	}
}
