package tools

import (
	"context"
	"strings"
	"testing"

	componenttool "github.com/cloudwego/eino/components/tool"
	"pilot/internal/observability"
)

type sourceStub struct{ query observability.Query }

func (s *sourceStub) Alerts(_ context.Context, q observability.Query) ([]observability.Alert, error) {
	s.query = q
	return []observability.Alert{}, nil
}
func (s *sourceStub) Metrics(_ context.Context, q observability.Query) ([]observability.MetricPoint, error) {
	s.query = q
	return []observability.MetricPoint{}, nil
}
func (s *sourceStub) Traces(_ context.Context, q observability.Query) ([]observability.TraceSpan, error) {
	s.query = q
	return []observability.TraceSpan{}, nil
}
func (s *sourceStub) QueryLogs(_ context.Context, q observability.Query) (observability.LogsResult, error) {
	s.query = q
	return observability.LogsResult{}, nil
}

func TestObservationToolsValidateAndPropagateWindow(t *testing.T) {
	if _, err := NewObservationTools((*sourceStub)(nil)); err == nil {
		t.Fatal("typed nil source accepted")
	}
	source := &sourceStub{}
	items, err := NewObservationTools(source)
	if err != nil || len(items) != 7 {
		t.Fatalf("construct %v %d", err, len(items))
	}
	for _, item := range items {
		info, _ := item.Info(context.Background())
		if info.Name == "query_logs" {
			tool := item.(componenttool.InvokableTool)
			if _, err := tool.InvokableRun(context.Background(), `{"duration_minutes":-1}`); err == nil {
				t.Fatal("invalid duration accepted")
			}
			if _, err := tool.InvokableRun(context.Background(), `{"duration_minutes":120,"level":"warning","service":"pilot-api"}`); err != nil {
				t.Fatal(err)
			}
			if source.query.DurationMinutes != 120 || source.query.Level != "WARN" {
				t.Fatal("window/level lost")
			}
		}
		if info.Name == "get_service_topology" {
			body, err := item.(componenttool.InvokableTool).InvokableRun(context.Background(), `{}`)
			if err != nil || !strings.Contains(body, "configured_dependencies") {
				t.Fatal("topology boundary missing")
			}
		}
	}
}

func TestAnomalyScanDoesNotMixSeries(t *testing.T) {
	points := make([]observability.MetricPoint, 0)
	for i := 0; i < 5; i++ {
		for _, v := range []float64{1, 10000} {
			v := v
			points = append(points, observability.MetricPoint{Value: &v, Labels: map[string]string{"series": strings.Repeat("x", int(v))}})
		}
	}
	result := scanAnomalies(points, 5)
	if len(result.Items) != 0 || result.Analyzed != 10 {
		t.Fatalf("mixed series: %+v", result)
	}
}
