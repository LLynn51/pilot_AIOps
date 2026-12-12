package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/trace"

	"pilot/internal/config"
)

type LogEntry struct {
	Timestamp  time.Time      `json:"timestamp"`
	Level      string         `json:"level"`
	Message    string         `json:"message"`
	TraceID    string         `json:"trace_id,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

type LogStore struct {
	baseURL  string
	username string
	password string
	index    string
	client   *http.Client
}

func NewLogStore(ctx context.Context, elastic config.ElasticsearchConfig, cfg config.ObservabilityConfig) (*LogStore, error) {
	store := &LogStore{
		baseURL: strings.TrimRight(elastic.Addresses[0], "/"), username: elastic.Username,
		password: elastic.Password, index: cfg.RuntimeLogIndex,
		client: &http.Client{Timeout: time.Duration(elastic.TimeoutSeconds) * time.Second},
	}
	if err := store.ensureIndex(ctx); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *LogStore) Index(ctx context.Context, entry LogEntry) error {
	body, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("encode runtime log: %w", err)
	}
	response, err := s.do(ctx, http.MethodPost, "/"+url.PathEscape(s.index)+"/_doc", body)
	if err != nil {
		return fmt.Errorf("index runtime log: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return logStatusError("index runtime log", response)
	}
	return nil
}

func (s *LogStore) Search(ctx context.Context, query, level string, limit int) ([]LogEntry, error) {
	return s.SearchQuery(ctx, Query{Query: query, Level: level, Limit: limit})
}

func (s *LogStore) SearchQuery(ctx context.Context, q Query) ([]LogEntry, error) {
	q, err := q.Normalize()
	if err != nil {
		return nil, err
	}
	query, level, limit := q.Query, q.Level, q.Limit
	must := make([]any, 0, 1)
	if query = strings.TrimSpace(query); query != "" {
		must = append(must, map[string]any{"simple_query_string": map[string]any{
			"query": query, "fields": []string{"message^2", "attributes"}, "default_operator": "and",
		}})
	}
	filter := make([]any, 0, 1)
	if level = strings.TrimSpace(strings.ToUpper(level)); level != "" {
		filter = append(filter, map[string]any{"term": map[string]any{"level": level}})
	}
	start, end := q.Window()
	filter = append(filter, map[string]any{"range": map[string]any{"timestamp": map[string]any{"gte": start.Format(time.RFC3339Nano), "lte": end.Format(time.RFC3339Nano)}}})
	if q.Service != "" {
		filter = append(filter, map[string]any{"term": map[string]any{"attributes.service": q.Service}})
	}
	if q.TraceID != "" {
		filter = append(filter, map[string]any{"term": map[string]any{"trace_id": q.TraceID}})
	}
	payload := map[string]any{
		"size":  limit,
		"sort":  []any{map[string]any{"timestamp": map[string]string{"order": "desc"}}},
		"query": map[string]any{"bool": map[string]any{"must": must, "filter": filter}},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode runtime log search: %w", err)
	}
	response, err := s.do(ctx, http.MethodPost, "/"+url.PathEscape(s.index)+"/_search", body)
	if err != nil {
		return nil, fmt.Errorf("search runtime logs: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, logStatusError("search runtime logs", response)
	}
	var result struct {
		TimedOut bool `json:"timed_out"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Hits []struct {
				Source LogEntry `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode runtime log search: %w", err)
	}
	if result.TimedOut || result.Shards.Failed > 0 {
		return nil, fmt.Errorf("runtime log search returned partial shard results")
	}
	entries := make([]LogEntry, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		entries = append(entries, hit.Source)
	}
	return entries, nil
}

func (s *LogStore) ensureIndex(ctx context.Context) error {
	path := "/" + url.PathEscape(s.index)
	response, err := s.do(ctx, http.MethodHead, path, nil)
	if err != nil {
		return fmt.Errorf("inspect runtime log index: %w", err)
	}
	if response.StatusCode == http.StatusOK {
		response.Body.Close()
		return nil
	}
	if response.StatusCode != http.StatusNotFound {
		err := logStatusError("inspect runtime log index", response)
		response.Body.Close()
		return err
	}
	response.Body.Close()
	mapping := []byte(`{
  "mappings": {
    "dynamic": "strict",
    "properties": {
      "timestamp": {"type": "date"},
      "level": {"type": "keyword"},
      "message": {"type": "text"},
      "trace_id": {"type": "keyword"},
      "attributes": {"type": "flattened"}
    }
  }
}`)
	response, err = s.do(ctx, http.MethodPut, path, mapping)
	if err != nil {
		return fmt.Errorf("create runtime log index: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return logStatusError("create runtime log index", response)
	}
	return nil
}

func (s *LogStore) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	if s.username != "" {
		request.SetBasicAuth(s.username, s.password)
	}
	return s.client.Do(request)
}

func logStatusError(action string, response *http.Response) error {
	contents, _ := io.ReadAll(io.LimitReader(response.Body, 4<<10))
	return fmt.Errorf("%s: status %d: %s", action, response.StatusCode, strings.TrimSpace(string(contents)))
}

type logCore struct {
	queueMu sync.RWMutex
	closed  bool
	store   *LogStore
	queue   chan LogEntry
	wg      sync.WaitGroup
	once    sync.Once
	dropped atomic.Uint64
	failed  atomic.Uint64
}

func newLogCore(store *LogStore, queueSize int) *logCore {
	core := &logCore{store: store, queue: make(chan LogEntry, queueSize)}
	core.wg.Add(1)
	go core.run()
	return core
}

func (c *logCore) enqueue(entry LogEntry) {
	c.queueMu.RLock()
	defer c.queueMu.RUnlock()
	if c.closed {
		return
	}
	select {
	case c.queue <- entry:
	default:
		c.dropped.Add(1)
	}
}

func (c *logCore) run() {
	defer c.wg.Done()
	for entry := range c.queue {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := c.store.Index(ctx, entry)
		cancel()
		if err != nil {
			c.failed.Add(1)
			fmt.Fprintf(os.Stderr, "pilot: export runtime log: %v\n", err)
		}
	}
}

func (c *logCore) close(ctx context.Context) error {
	c.once.Do(func() { c.queueMu.Lock(); c.closed = true; close(c.queue); c.queueMu.Unlock() })
	done := make(chan struct{})
	go func() {
		c.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		if dropped := c.dropped.Load(); dropped > 0 {
			return fmt.Errorf("runtime log queue dropped %d entries", dropped)
		}
		if failed := c.failed.Load(); failed > 0 {
			return fmt.Errorf("runtime log export failed for %d entries", failed)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func traceIDFromContext(ctx context.Context) string {
	spanContext := trace.SpanContextFromContext(ctx)
	if !spanContext.IsValid() {
		return ""
	}
	return spanContext.TraceID().String()
}
