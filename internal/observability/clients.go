package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"

	"pilot/internal/config"
)

var jsonMarshal = json.Marshal

type Sources struct {
	PrometheusURL string
	JaegerURL     string
	Logs          *LogStore
	client        *http.Client
}

func NewSources(cfg config.ObservabilityConfig, logs *LogStore) *Sources {
	timeout := cfg.QueryTimeoutSeconds
	if timeout <= 0 {
		timeout = 10
	}
	return &Sources{PrometheusURL: strings.TrimRight(cfg.PrometheusURL, "/"), JaegerURL: strings.TrimRight(cfg.JaegerURL, "/"), Logs: logs, client: &http.Client{Timeout: time.Duration(timeout) * time.Second}}
}

func (s *Sources) get(ctx context.Context, name, endpoint string, dst any) (err error) {
	ctx, span := otel.Tracer("pilot/observability").Start(ctx, name)
	defer span.End()
	defer func() {
		if err != nil {
			span.SetStatus(codes.Error, "data source query failed")
		}
	}()
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("data source URL is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return err
	}
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))
	resp, err := s.client.Do(req)
	if err != nil {
		return errors.New("data source connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("data source status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil {
		return err
	}
	if len(body) > 8<<20 {
		return errors.New("data source response exceeds budget")
	}
	if err = json.Unmarshal(body, dst); err != nil {
		return errors.New("invalid data source response")
	}
	return nil
}

func (s *Sources) Alerts(ctx context.Context, q Query) ([]Alert, error) {
	q, err := q.Normalize()
	if err != nil {
		return nil, err
	}
	var body struct {
		Status string `json:"status"`
		Data   struct {
			Alerts []struct {
				Labels      map[string]string `json:"labels"`
				Annotations map[string]string `json:"annotations"`
				State       string            `json:"state"`
				ActiveAt    time.Time         `json:"activeAt"`
			} `json:"alerts"`
		} `json:"data"`
	}
	if err = s.get(ctx, "prometheus.alerts", s.PrometheusURL+"/api/v1/alerts", &body); err != nil {
		return nil, err
	}
	if body.Status != "success" {
		return nil, errors.New("Prometheus alerts query failed")
	}
	items := make([]Alert, 0)
	for _, a := range body.Data.Alerts {
		if q.Service != "" && a.Labels["service"] != q.Service {
			continue
		}
		if q.Status != "" && a.State != q.Status {
			continue
		}
		if q.Severity != "" && a.Labels["severity"] != q.Severity {
			continue
		}
		items = append(items, Alert{Name: a.Labels["alertname"], State: a.State, ActiveAt: a.ActiveAt, Labels: a.Labels, Annotations: a.Annotations})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].ActiveAt.After(items[j].ActiveAt) })
	if len(items) > q.Limit {
		items = items[:q.Limit]
	}
	return items, nil
}

func (s *Sources) Metrics(ctx context.Context, q Query) ([]MetricPoint, error) {
	q, err := q.Normalize()
	if err != nil {
		return nil, err
	}
	if q.Query == "" {
		q.Query = "up"
	}
	start, end := q.Window()
	step := max(15, q.DurationMinutes*60/240)
	params := url.Values{"query": {q.Query}, "start": {strconv.FormatInt(start.Unix(), 10)}, "end": {strconv.FormatInt(end.Unix(), 10)}, "step": {strconv.Itoa(step) + "s"}}
	var body struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string   `json:"metric"`
				Values [][]json.RawMessage `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err = s.get(ctx, "prometheus.query_range", s.PrometheusURL+"/api/v1/query_range?"+params.Encode(), &body); err != nil {
		return nil, err
	}
	if body.Status != "success" || body.Data.ResultType != "matrix" {
		return nil, errors.New("Prometheus range query failed")
	}
	items := make([]MetricPoint, 0)
	for _, series := range body.Data.Result {
		if q.Service != "" && series.Metric["service"] != q.Service {
			continue
		}
		for _, pair := range series.Values {
			if len(pair) != 2 {
				return nil, errors.New("invalid metric sample")
			}
			var ts float64
			var str string
			if json.Unmarshal(pair[0], &ts) != nil || json.Unmarshal(pair[1], &str) != nil {
				return nil, errors.New("invalid metric sample")
			}
			v, err := strconv.ParseFloat(str, 64)
			if err != nil {
				return nil, errors.New("invalid metric value")
			}
			seconds, fraction := math.Modf(ts)
			if ts < 0 || ts > 253402300799 {
				return nil, errors.New("metric timestamp out of range")
			}
			point := MetricPoint{Timestamp: time.Unix(int64(seconds), int64(math.Round(fraction*1e9))).UTC(), Value: finite(v), Labels: series.Metric}
			if point.Value == nil {
				point.Special = str
			}
			items = append(items, point)
			if len(items) > 20000 {
				return nil, errors.New("too many metric samples; narrow query")
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Timestamp.Before(items[j].Timestamp) })
	return items, nil
}

func (s *Sources) Traces(ctx context.Context, q Query) ([]TraceSpan, error) {
	q, err := q.Normalize()
	if err != nil {
		return nil, err
	}
	if q.TraceID == "" {
		return nil, errors.New("trace ID is required")
	}
	var body struct {
		Data []struct {
			Spans []struct {
				TraceID    string `json:"traceID"`
				SpanID     string `json:"spanID"`
				Operation  string `json:"operationName"`
				StartTime  int64  `json:"startTime"`
				Duration   int64  `json:"duration"`
				ProcessID  string `json:"processID"`
				References []struct {
					Type   string `json:"refType"`
					SpanID string `json:"spanID"`
				} `json:"references"`
			} `json:"spans"`
			Processes map[string]struct {
				Service string `json:"serviceName"`
			} `json:"processes"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if err = s.get(ctx, "jaeger.trace", s.JaegerURL+"/api/traces/"+q.TraceID, &body); err != nil {
		return nil, err
	}
	if len(body.Errors) > 0 {
		return nil, errors.New("Jaeger returned errors")
	}
	items := make([]TraceSpan, 0)
	for _, trace := range body.Data {
		for _, span := range trace.Spans {
			service := trace.Processes[span.ProcessID].Service
			if q.Service != "" && service != q.Service {
				continue
			}
			parent := ""
			for _, ref := range span.References {
				if ref.Type == "CHILD_OF" {
					parent = ref.SpanID
					break
				}
			}
			items = append(items, TraceSpan{TraceID: span.TraceID, SpanID: span.SpanID, ParentID: parent, Service: service, Operation: span.Operation, StartTime: time.UnixMicro(span.StartTime).UTC(), DurationUS: span.Duration})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].StartTime.Before(items[j].StartTime) })
	if len(items) > q.Limit {
		items = items[:q.Limit]
	}
	return items, nil
}

func (s *Sources) QueryLogs(ctx context.Context, q Query) (LogsResult, error) {
	q, err := q.Normalize()
	if err != nil {
		return LogsResult{}, err
	}
	if s.Logs == nil {
		return LogsResult{}, errors.New("log source unavailable")
	}
	items, err := s.Logs.SearchQuery(ctx, q)
	if err != nil {
		return LogsResult{}, err
	}
	return SummarizeLogs(items, q.OutputRunes), nil
}

func MetricSummary(points []MetricPoint) string { return metricSummary(points) }
