package observability

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var servicePattern = regexp.MustCompile(`^[\p{L}\p{N}._-]{1,128}$`)
var tracePattern = regexp.MustCompile(`^(?:[0-9a-fA-F]{16}|[0-9a-fA-F]{32})$`)

// Query is shared by the HTTP and tool surfaces; invalid explicit budgets are rejected.
type Query struct {
	Service         string `json:"service"`
	Query           string `json:"query"`
	Level           string `json:"level"`
	DurationMinutes int    `json:"duration_minutes"`
	Limit           int    `json:"limit"`
	OutputRunes     int    `json:"output_rune_budget"`
	TraceID         string `json:"trace_id"`
	Status          string `json:"status"`
	Severity        string `json:"severity"`
}

func (q Query) Normalize() (Query, error) {
	q.Service = strings.TrimSpace(q.Service)
	q.Query = strings.TrimSpace(q.Query)
	q.Level = strings.ToUpper(strings.TrimSpace(q.Level))
	q.TraceID = strings.ToLower(strings.TrimSpace(q.TraceID))
	q.Status = strings.ToLower(strings.TrimSpace(q.Status))
	q.Severity = strings.ToLower(strings.TrimSpace(q.Severity))
	if q.Service != "" && !servicePattern.MatchString(q.Service) {
		return q, errors.New("invalid service")
	}
	if q.TraceID != "" && (!tracePattern.MatchString(q.TraceID) || strings.Trim(q.TraceID, "0") == "") {
		return q, errors.New("invalid trace ID")
	}
	if len([]rune(q.Query)) > 1000 || strings.IndexFunc(q.Query, unicode.IsControl) >= 0 {
		return q, errors.New("invalid query")
	}
	switch q.Level {
	case "ALL", "全部":
		q.Level = ""
	case "WARNING":
		q.Level = "WARN"
	case "", "DEBUG", "INFO", "WARN", "ERROR", "FATAL":
	default:
		return q, errors.New("invalid level")
	}
	switch q.Status {
	case "all":
		q.Status = ""
	case "", "firing", "pending":
	default:
		return q, errors.New("invalid alert state; Prometheus only exposes active alerts")
	}
	switch q.Severity {
	case "", "critical", "warning", "info":
	default:
		return q, errors.New("invalid severity")
	}
	if q.DurationMinutes == 0 {
		q.DurationMinutes = 30
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.OutputRunes == 0 {
		q.OutputRunes = 12000
	}
	if q.DurationMinutes < 1 || q.DurationMinutes > 1440 || q.Limit < 1 || q.Limit > 500 || q.OutputRunes < 256 || q.OutputRunes > 100000 {
		return q, errors.New("query budget out of range")
	}
	return q, nil
}

func (q Query) Window() (time.Time, time.Time) {
	end := time.Now().UTC()
	return end.Add(-time.Duration(q.DurationMinutes) * time.Minute), end
}

type Alert struct {
	Name        string            `json:"name"`
	State       string            `json:"state"`
	ActiveAt    time.Time         `json:"active_at"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type MetricPoint struct {
	Timestamp time.Time         `json:"timestamp"`
	Value     *float64          `json:"value"` // Prometheus NaN/Inf are represented as null, never as zero.
	Special   string            `json:"special,omitempty"`
	Labels    map[string]string `json:"labels"`
}

func finite(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

type TraceSpan struct {
	TraceID    string    `json:"trace_id"`
	SpanID     string    `json:"span_id"`
	ParentID   string    `json:"parent_id,omitempty"`
	Service    string    `json:"service"`
	Operation  string    `json:"operation"`
	StartTime  time.Time `json:"start_time"`
	DurationUS int64     `json:"duration_us"`
}

type LogSummary struct {
	Collected int            `json:"collected_count"`
	Returned  int            `json:"returned_count"`
	Omitted   int            `json:"omitted_count"`
	Truncated bool           `json:"truncated"`
	Levels    map[string]int `json:"levels"`
}
type LogsResult struct {
	Items   []LogEntry `json:"items"`
	Summary LogSummary `json:"summary"`
}

// SummarizeLogs bounds ALL textual fields, including arbitrary attributes, by serialized rune count.
func SummarizeLogs(entries []LogEntry, budget int) LogsResult {
	result := LogsResult{Items: make([]LogEntry, 0), Summary: LogSummary{Collected: len(entries), Levels: map[string]int{}}}
	for _, entry := range entries {
		result.Summary.Levels[entry.Level]++
		// Attributes may include large or nested values. Marshal once rather than budget message alone.
		encoded, err := json.Marshal(entry)
		if err != nil {
			result.Summary.Truncated = true
			continue
		}
		size := len([]rune(string(encoded)))
		if size > budget {
			result.Summary.Truncated = true
			continue
		}
		budget -= size
		result.Items = append(result.Items, entry)
	}
	result.Summary.Returned = len(result.Items)
	result.Summary.Omitted = len(entries) - len(result.Items)
	return result
}

func metricSummary(points []MetricPoint) string {
	count := 0
	sum := 0.0
	var latest *float64
	var latestAt time.Time
	for _, p := range points {
		if p.Value != nil {
			count++
			sum += *p.Value
			if latest == nil || p.Timestamp.After(latestAt) {
				latest = p.Value
				latestAt = p.Timestamp
			}
		}
	}
	if count == 0 {
		return "no finite samples"
	}
	return fmt.Sprintf("finite_samples=%d mean=%g latest=%g (all returned series)", count, sum/float64(count), *latest)
}
