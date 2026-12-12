package knowledge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"pilot/internal/config"
)

type stubEmbedder struct {
	failQuery bool
	gate      chan struct{}
	entered   chan struct{}
}

func (e *stubEmbedder) EmbedDocuments(_ context.Context, texts []string) ([][]float64, error) {
	if e.gate != nil {
		e.entered <- struct{}{}
		<-e.gate
	}
	vectors := make([][]float64, len(texts))
	for i := range vectors {
		vectors[i] = []float64{.1, .2, .3}
	}
	return vectors, nil
}
func (e *stubEmbedder) EmbedQuery(context.Context, string) ([]float64, error) {
	if e.failQuery {
		return nil, errors.New("embedding unavailable")
	}
	return []float64{.1, .2, .3}, nil
}

type esFixture struct {
	mu                                              sync.Mutex
	chunks                                          map[string]Document
	manifests                                       map[string]manifestRecord
	failBulk, failBM25, failVector, legacy, lostAck bool
}

func newFixture(t *testing.T) (*Store, *esFixture, *stubEmbedder) {
	t.Helper()
	f := &esFixture{chunks: map[string]Document{}, manifests: map[string]manifestRecord{}}
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(server.Close)
	embed := &stubEmbedder{}
	rag := config.DefaultRAG()
	rag.ChunkSize = 64
	rag.ChunkOverlap = 8
	store, err := NewStore(context.Background(), config.ElasticsearchConfig{Addresses: []string{server.URL}, KnowledgeIndex: "test", TimeoutSeconds: 2}, embed, 3, rag)
	if err != nil {
		t.Fatal(err)
	}
	return store, f, embed
}
func (f *esFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	write := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
	switch {
	case r.URL.Path == "/":
		write(map[string]any{})
	case r.Method == "HEAD":
		w.WriteHeader(200)
	case strings.HasSuffix(r.URL.Path, "/_mapping"):
		schema := "chunks_v1"
		if f.legacy {
			schema = "legacy"
		}
		write(map[string]any{"test": map[string]any{"mappings": map[string]any{"_meta": map[string]any{"pilot_schema": schema}, "properties": map[string]any{"embedding": map[string]any{"dims": 3}, "doc_id": map[string]any{"type": "keyword"}, "chunk_id": map[string]any{"type": "keyword"}, "version": map[string]any{"type": "keyword"}}}}})
	case strings.Contains(r.URL.Path, "test_manifests/_doc/"):
		id := strings.TrimPrefix(r.URL.Path, "/test_manifests/_doc/")
		old, found := f.manifests[id]
		if r.Method == "GET" {
			if !found {
				w.WriteHeader(404)
				write(map[string]any{"found": false})
			} else {
				write(old)
			}
			return
		}
		if r.Method == "DELETE" {
			if !found {
				w.WriteHeader(404)
				return
			}
			delete(f.manifests, id)
			write(map[string]any{"result": "deleted"})
			return
		}
		if (r.URL.Query().Get("op_type") == "create" && found) || (r.URL.Query().Has("if_seq_no") && r.URL.Query().Get("if_seq_no") != fmt.Sprint(old.Seq)) {
			w.WriteHeader(409)
			return
		}
		var next manifest
		json.NewDecoder(r.Body).Decode(&next)
		f.manifests[id] = manifestRecord{Source: next, Found: true, Seq: old.Seq + 1, Term: 1}
		if f.lostAck {
			f.lostAck = false
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		write(map[string]any{"result": "created"})
	case strings.HasSuffix(r.URL.Path, "/_mget"):
		var body struct {
			IDs []string `json:"ids"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		docs := make([]manifestRecord, 0)
		for _, id := range body.IDs {
			docs = append(docs, f.manifests[id])
		}
		write(map[string]any{"docs": docs})
	case r.URL.Path == "/_bulk":
		scanner := bufio.NewScanner(r.Body)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		items := make([]any, 0)
		for scanner.Scan() {
			var meta map[string]map[string]string
			json.Unmarshal(scanner.Bytes(), &meta)
			scanner.Scan()
			var doc Document
			json.Unmarshal(scanner.Bytes(), &doc)
			status := 201
			if f.failBulk && len(items) == 1 {
				status = 400
			} else {
				f.chunks[meta["index"]["_id"]] = doc
			}
			items = append(items, map[string]any{"index": map[string]any{"status": status}})
		}
		write(map[string]any{"errors": f.failBulk, "items": items})
	case strings.HasSuffix(r.URL.Path, "/_delete_by_query"):
		var body struct {
			Query struct {
				Bool struct {
					Filter []struct {
						Term map[string]string `json:"term"`
					} `json:"filter"`
				} `json:"bool"`
			} `json:"query"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		id, version := body.Query.Bool.Filter[0].Term["doc_id"], body.Query.Bool.Filter[1].Term["version"]
		deleted := 0
		for key, doc := range f.chunks {
			if doc.DocID == id && doc.Version == version {
				delete(f.chunks, key)
				deleted++
			}
		}
		write(map[string]any{"deleted": deleted, "failures": []any{}, "timed_out": false})
	case strings.HasSuffix(r.URL.Path, "/_search"):
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		_, vector := body["knn"]
		if (vector && f.failVector) || (!vector && f.failBM25) {
			w.WriteHeader(503)
			return
		}
		keys := make([]string, 0, len(f.chunks))
		for key := range f.chunks {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		hits := make([]any, 0)
		for _, key := range keys {
			hits = append(hits, map[string]any{"_id": key, "_score": 2.5, "_source": f.chunks[key]})
		}
		write(map[string]any{"hits": map[string]any{"hits": hits}})
	default:
		w.WriteHeader(404)
	}
}

func TestChunkLifecycleAndAtomicReplacement(t *testing.T) {
	store, f, _ := newFixture(t)
	ctx := context.Background()
	doc, err := store.Upsert(ctx, Document{ID: "runbook", Title: "延迟", Content: strings.Repeat("检查数据库连接池。", 40)})
	if err != nil || doc.ChunkCount < 2 {
		t.Fatalf("upload %+v %v", doc, err)
	}
	report, err := store.SearchDetailed(ctx, "延迟", 10)
	if err != nil || len(report.Items) != 2 {
		t.Fatalf("diversity %+v %v", report, err)
	}
	for _, hit := range report.Items {
		if hit.Document.Content == doc.Content || hit.Document.DocID != "runbook" || hit.Document.ChunkID == "" || hit.Document.Version != doc.Version {
			t.Fatalf("not an active chunk %+v", hit)
		}
	}
	f.mu.Lock()
	f.failBulk = true
	f.mu.Unlock()
	if _, err = store.Upsert(ctx, Document{ID: "runbook", Title: "新内容", Content: strings.Repeat("replacement ", 30)}); err == nil {
		t.Fatal("partial bulk accepted")
	}
	report, err = store.SearchDetailed(ctx, "延迟", 10)
	if err != nil || len(report.Items) == 0 || report.Items[0].Document.Version != doc.Version {
		t.Fatal("old knowledge lost after failed replacement")
	}
	f.mu.Lock()
	f.failBulk = false
	f.mu.Unlock()
	newer, err := store.Upsert(ctx, Document{ID: "runbook", Title: "新内容", Content: strings.Repeat("replacement ", 30)})
	if err != nil || newer.Version == doc.Version {
		t.Fatalf("replace %v", err)
	}
	same, err := store.Upsert(ctx, Document{ID: "runbook", Title: "新内容", Content: strings.Repeat("replacement ", 30)})
	if err != nil || same.Version != newer.Version {
		t.Fatal("identical upload is not idempotent")
	}
	for _, chunk := range f.chunks {
		if chunk.Version != newer.Version {
			t.Fatal("old physical chunks retained")
		}
	}
	if deleted, err := store.Delete(ctx, "runbook"); err != nil || !deleted {
		t.Fatalf("delete %v %v", deleted, err)
	}
	if deleted, err := store.Delete(ctx, "runbook"); err != nil || deleted {
		t.Fatal("second delete not idempotent")
	}
}

func TestRecallFallbacksAndUnpublishedChunks(t *testing.T) {
	store, f, embed := newFixture(t)
	ctx := context.Background()
	doc, err := store.Upsert(ctx, Document{ID: "a", Title: "A", Content: "known content"})
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.chunks["unpublished"] = Document{DocID: doc.ID, ChunkID: "fake", Version: "staging", Title: "fake"}
	f.mu.Unlock()
	embed.failQuery = true
	report, err := store.SearchDetailed(ctx, "known", 10)
	if err != nil || !report.Degraded || report.Method != "bm25" || len(report.Items) != 1 {
		t.Fatalf("fallback %+v %v", report, err)
	}
	f.mu.Lock()
	f.failBM25 = true
	f.mu.Unlock()
	if _, err = store.SearchDetailed(ctx, "known", 10); err == nil {
		t.Fatal("both failures hidden")
	}
	embed.failQuery = false
	report, err = store.SearchDetailed(ctx, "known", 10)
	if err != nil || !report.Degraded || report.Method != "vector" {
		t.Fatal("vector-only fallback failed")
	}
}

func TestConcurrentReplacementAndLostPublishResponse(t *testing.T) {
	store, f, embed := newFixture(t)
	ctx := context.Background()
	_, err := store.Upsert(ctx, Document{ID: "a", Title: "old", Content: "old content"})
	if err != nil {
		t.Fatal(err)
	}
	embed.gate = make(chan struct{})
	embed.entered = make(chan struct{}, 2)
	results := make(chan error, 2)
	for _, text := range []string{"first", "second"} {
		go func(text string) {
			_, e := store.Upsert(ctx, Document{ID: "a", Title: text, Content: text})
			results <- e
		}(text)
	}
	<-embed.entered
	<-embed.entered
	close(embed.gate)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, ErrConflict)) || (second == nil && errors.Is(first, ErrConflict))) {
		t.Fatalf("CAS results %v %v", first, second)
	}
	embed.gate = nil
	f.mu.Lock()
	f.lostAck = true
	f.mu.Unlock()
	doc, err := store.Upsert(ctx, Document{ID: "a", Title: "ack lost", Content: "committed despite lost ack"})
	if err != nil {
		t.Fatal(err)
	}
	report, err := store.SearchDetailed(ctx, "ack", 3)
	if err != nil || len(report.Items) != 1 || report.Items[0].Document.Version != doc.Version {
		t.Fatal("committed chunks removed after lost acknowledgment")
	}
}

func TestLegacySchemaFailsWithMigrationInstructions(t *testing.T) {
	store, f, _ := newFixture(t)
	f.mu.Lock()
	f.legacy = true
	f.mu.Unlock()
	if err := store.ensureIndex(context.Background()); err == nil || !strings.Contains(err.Error(), "RAG_MIGRATION") {
		t.Fatalf("legacy schema: %v", err)
	}
}

func TestPartialShardResultsAreNotPresentedAsCompleteRecall(t *testing.T) {
	for _, body := range []string{`{"timed_out":true,"hits":{"hits":[]}}`, `{"_shards":{"failed":1},"hits":{"hits":[]}}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		s := &Store{baseURL: server.URL, index: "test", client: server.Client()}
		if _, err := s.search(context.Background(), map[string]any{}); err == nil {
			t.Fatal("partial recall hidden")
		}
		server.Close()
	}
}

func TestReciprocalRankFusionUsesChunkIdentity(t *testing.T) {
	a := SearchResult{Document: Document{ID: "same", ChunkID: "a"}, Score: 10}
	b := SearchResult{Document: Document{ID: "same", ChunkID: "b"}, Score: 8}
	result := reciprocalRankFusion([]SearchResult{a, b}, []SearchResult{b}, 10)
	if len(result) != 2 || result[0].Document.ChunkID != "b" {
		t.Fatal("chunks collapsed by document ID")
	}
}
