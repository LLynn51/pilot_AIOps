package knowledge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pilot/internal/config"
)

type stubEmbedder struct{}

func (stubEmbedder) EmbedDocuments(context.Context, []string) ([][]float64, error) {
	return [][]float64{{0.1, 0.2, 0.3}}, nil
}

func (stubEmbedder) EmbedQuery(context.Context, string) ([]float64, error) {
	return []float64{0.1, 0.2, 0.3}, nil
}

func TestStoreLifecycle(t *testing.T) {
	var indexExists bool
	var indexed Document
	var searchCount int
	var vectorSearchCount int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if username, password, ok := r.BasicAuth(); !ok || username != "elastic" || password != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodHead && r.URL.Path == "/pilot_knowledge":
			if indexExists {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		case r.Method == http.MethodPut && r.URL.Path == "/pilot_knowledge":
			indexExists = true
			writeJSON(t, w, http.StatusOK, map[string]bool{"acknowledged": true})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/pilot_knowledge/_doc/"):
			if err := json.NewDecoder(r.Body).Decode(&indexed); err != nil {
				t.Fatalf("decode indexed document: %v", err)
			}
			writeJSON(t, w, http.StatusCreated, map[string]string{"result": "created"})
		case r.Method == http.MethodPost && r.URL.Path == "/pilot_knowledge/_search":
			searchCount++
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode search payload: %v", err)
			}
			if _, ok := payload["knn"]; ok {
				vectorSearchCount++
			}
			writeJSON(t, w, http.StatusOK, map[string]any{"hits": map[string]any{"hits": []any{
				map[string]any{"_id": indexed.ID, "_score": 2.5, "_source": indexed},
			}}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/pilot_knowledge/_doc/"):
			writeJSON(t, w, http.StatusOK, map[string]string{"result": "deleted"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	store, err := NewStore(context.Background(), config.ElasticsearchConfig{
		Addresses: []string{server.URL}, Username: "elastic", Password: "secret",
		KnowledgeIndex: "pilot_knowledge", TimeoutSeconds: 2,
	}, stubEmbedder{}, 3)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	document, err := store.Upsert(context.Background(), Document{Title: "延迟排查", Content: "先检查错误率", Source: "runbook"})
	if err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	if document.ID == "" || indexed.ID != document.ID {
		t.Fatalf("document ID = %q, indexed ID = %q", document.ID, indexed.ID)
	}
	results, err := store.Search(context.Background(), "延迟", 3)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(results) != 1 || results[0].Document.Title != "延迟排查" || results[0].Score <= 0 {
		t.Fatalf("unexpected results: %+v", results)
	}
	if searchCount != 2 || vectorSearchCount != 1 {
		t.Fatalf("search count = %d, vector search count = %d", searchCount, vectorSearchCount)
	}
	deleted, err := store.Delete(context.Background(), document.ID)
	if err != nil || !deleted {
		t.Fatalf("Delete() = %v, %v", deleted, err)
	}
}

func TestReciprocalRankFusionCombinesRankings(t *testing.T) {
	doc := func(id string) SearchResult { return SearchResult{Document: Document{ID: id}} }
	results := reciprocalRankFusion(
		[]SearchResult{doc("a"), doc("b")},
		[]SearchResult{doc("b"), doc("c")},
		3,
	)
	if len(results) != 3 || results[0].Document.ID != "b" {
		t.Fatalf("fused results = %+v", results)
	}
}

func writeJSON(t *testing.T, w http.ResponseWriter, status int, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}
