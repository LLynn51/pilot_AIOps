package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pilot/internal/config"
)

func TestLogStoreIndexesAndSearches(t *testing.T) {
	var indexed LogEntry
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/pilot_runtime_logs":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPut && r.URL.Path == "/pilot_runtime_logs":
			writeLogJSON(t, w, http.StatusOK, map[string]bool{"acknowledged": true})
		case r.Method == http.MethodPost && r.URL.Path == "/pilot_runtime_logs/_doc":
			if err := json.NewDecoder(r.Body).Decode(&indexed); err != nil {
				t.Fatalf("decode log entry: %v", err)
			}
			writeLogJSON(t, w, http.StatusCreated, map[string]string{"result": "created"})
		case r.Method == http.MethodPost && r.URL.Path == "/pilot_runtime_logs/_search":
			writeLogJSON(t, w, http.StatusOK, map[string]any{"hits": map[string]any{"hits": []any{
				map[string]any{"_source": indexed},
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	store, err := NewLogStore(context.Background(), config.ElasticsearchConfig{
		Addresses: []string{server.URL}, KnowledgeIndex: "unused", TimeoutSeconds: 2,
	}, config.ObservabilityConfig{RuntimeLogIndex: "pilot_runtime_logs"})
	if err != nil {
		t.Fatalf("NewLogStore() error = %v", err)
	}
	entry := LogEntry{Timestamp: time.Now().UTC(), Level: "INFO", Message: "chat request", TraceID: "abc"}
	if err := store.Index(context.Background(), entry); err != nil {
		t.Fatalf("Index() error = %v", err)
	}
	entries, err := store.Search(context.Background(), "chat", "INFO", 10)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(entries) != 1 || entries[0].Message != entry.Message || entries[0].TraceID != "abc" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestLogPipelineFlushesQueuedEntries(t *testing.T) {
	indexed := make(chan LogEntry, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/_doc"):
			var entry LogEntry
			if err := json.NewDecoder(r.Body).Decode(&entry); err != nil {
				t.Fatalf("decode log entry: %v", err)
			}
			indexed <- entry
			writeLogJSON(t, w, http.StatusCreated, map[string]string{"result": "created"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store, err := NewLogStore(context.Background(), config.ElasticsearchConfig{
		Addresses: []string{server.URL}, TimeoutSeconds: 2,
	}, config.ObservabilityConfig{RuntimeLogIndex: "logs"})
	if err != nil {
		t.Fatalf("NewLogStore() error = %v", err)
	}
	pipeline := NewLogPipeline(store, 4)
	pipeline.Logger().Info("service started", "address", ":8080")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := pipeline.Close(ctx); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	entry := <-indexed
	if entry.Message != "service started" || entry.Attributes["address"] != ":8080" {
		t.Fatalf("entry = %+v", entry)
	}
}

func writeLogJSON(t *testing.T, w http.ResponseWriter, status int, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}
