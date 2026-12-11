package knowledge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"pilot/internal/config"
)

const maxResponseBytes = 4 << 20

type Document struct {
	ID        string            `json:"id"`
	Title     string            `json:"title"`
	Content   string            `json:"content"`
	Source    string            `json:"source,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	UpdatedAt time.Time         `json:"updated_at"`
}

type SearchResult struct {
	Document Document `json:"document"`
	Score    float64  `json:"score"`
}

type Store struct {
	baseURL  string
	username string
	password string
	index    string
	client   *http.Client
	embedder Embedder
	dims     int
}

type Embedder interface {
	EmbedDocuments(ctx context.Context, texts []string) ([][]float64, error)
	EmbedQuery(ctx context.Context, text string) ([]float64, error)
}

func NewStore(ctx context.Context, cfg config.ElasticsearchConfig, embedder Embedder, dimensions int) (*Store, error) {
	if embedder == nil || dimensions <= 0 {
		return nil, errors.New("knowledge embedder and dimensions are required")
	}
	store := &Store{
		baseURL:  strings.TrimRight(cfg.Addresses[0], "/"),
		username: cfg.Username,
		password: cfg.Password,
		index:    cfg.KnowledgeIndex,
		client:   &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second},
		embedder: embedder,
		dims:     dimensions,
	}
	if _, err := url.ParseRequestURI(store.baseURL); err != nil {
		return nil, fmt.Errorf("invalid Elasticsearch address: %w", err)
	}
	if err := store.Ping(ctx); err != nil {
		return nil, err
	}
	if err := store.ensureIndex(ctx); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) Ping(ctx context.Context) error {
	response, err := s.do(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return fmt.Errorf("ping Elasticsearch: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return statusError("ping Elasticsearch", response)
	}
	return nil
}

func (s *Store) Upsert(ctx context.Context, document Document) (Document, error) {
	document.Title = strings.TrimSpace(document.Title)
	document.Content = strings.TrimSpace(document.Content)
	document.Source = strings.TrimSpace(document.Source)
	if document.ID == "" {
		document.ID = documentID(document.Title, document.Content)
	}
	document.UpdatedAt = time.Now().UTC()
	vectors, err := s.embedder.EmbedDocuments(ctx, []string{embeddingText(document.Title, document.Content)})
	if err != nil {
		return Document{}, fmt.Errorf("embed knowledge document: %w", err)
	}
	if len(vectors) != 1 || len(vectors[0]) != s.dims {
		return Document{}, errors.New("knowledge document embedding has invalid dimensions")
	}

	body, err := json.Marshal(struct {
		Document
		Embedding []float64 `json:"embedding"`
	}{Document: document, Embedding: vectors[0]})
	if err != nil {
		return Document{}, fmt.Errorf("encode knowledge document: %w", err)
	}
	path := fmt.Sprintf("/%s/_doc/%s?refresh=wait_for", url.PathEscape(s.index), url.PathEscape(document.ID))
	response, err := s.do(ctx, http.MethodPut, path, body)
	if err != nil {
		return Document{}, fmt.Errorf("index knowledge document: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		return Document{}, statusError("index knowledge document", response)
	}
	return document, nil
}

func (s *Store) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	vector, err := s.embedder.EmbedQuery(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("embed knowledge query: %w", err)
	}
	if len(vector) != s.dims {
		return nil, errors.New("knowledge query embedding has invalid dimensions")
	}
	candidateLimit := limit * 2
	if candidateLimit < 10 {
		candidateLimit = 10
	}
	bm25Payload := map[string]any{
		"size":    candidateLimit,
		"_source": map[string]any{"excludes": []string{"embedding"}},
		"query": map[string]any{
			"multi_match": map[string]any{
				"query":  query,
				"fields": []string{"title^3", "content", "source^2"},
				"type":   "best_fields",
			},
		},
	}
	bm25, err := s.search(ctx, bm25Payload)
	if err != nil {
		return nil, err
	}
	vectorPayload := map[string]any{
		"size":    candidateLimit,
		"_source": map[string]any{"excludes": []string{"embedding"}},
		"knn": map[string]any{
			"field": "embedding", "query_vector": vector,
			"k": candidateLimit, "num_candidates": max(candidateLimit*5, 100),
		},
	}
	semantic, err := s.search(ctx, vectorPayload)
	if err != nil {
		return nil, err
	}
	return reciprocalRankFusion(bm25, semantic, limit), nil
}

func (s *Store) search(ctx context.Context, payload map[string]any) ([]SearchResult, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode knowledge search: %w", err)
	}
	path := fmt.Sprintf("/%s/_search", url.PathEscape(s.index))
	response, err := s.do(ctx, http.MethodPost, path, body)
	if err != nil {
		return nil, fmt.Errorf("search knowledge documents: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, statusError("search knowledge documents", response)
	}
	var result struct {
		Hits struct {
			Hits []struct {
				ID     string   `json:"_id"`
				Score  float64  `json:"_score"`
				Source Document `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := decodeResponse(response, &result); err != nil {
		return nil, fmt.Errorf("decode knowledge search: %w", err)
	}
	items := make([]SearchResult, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		hit.Source.ID = hit.ID
		items = append(items, SearchResult{Document: hit.Source, Score: hit.Score})
	}
	return items, nil
}

func (s *Store) Delete(ctx context.Context, id string) (bool, error) {
	path := fmt.Sprintf("/%s/_doc/%s?refresh=wait_for", url.PathEscape(s.index), url.PathEscape(id))
	response, err := s.do(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return false, fmt.Errorf("delete knowledge document: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if response.StatusCode != http.StatusOK {
		return false, statusError("delete knowledge document", response)
	}
	return true, nil
}

func (s *Store) ensureIndex(ctx context.Context) error {
	path := "/" + url.PathEscape(s.index)
	response, err := s.do(ctx, http.MethodHead, path, nil)
	if err != nil {
		return fmt.Errorf("inspect knowledge index: %w", err)
	}
	if response.StatusCode == http.StatusOK {
		response.Body.Close()
		return s.ensureVectorMapping(ctx)
	}
	if response.StatusCode != http.StatusNotFound {
		err := statusError("inspect knowledge index", response)
		response.Body.Close()
		return err
	}
	response.Body.Close()

	mapping := []byte(fmt.Sprintf(`{
  "mappings": {
    "dynamic": "strict",
    "properties": {
      "id": {"type": "keyword"},
      "title": {"type": "text"},
      "content": {"type": "text"},
      "source": {"type": "keyword"},
      "metadata": {"type": "object", "enabled": false},
	  "updated_at": {"type": "date"},
	  "embedding": {"type": "dense_vector", "dims": %d, "index": true, "similarity": "cosine"}
    }
  }
}`, s.dims))
	response, err = s.do(ctx, http.MethodPut, path, mapping)
	if err != nil {
		return fmt.Errorf("create knowledge index: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return statusError("create knowledge index", response)
	}
	return nil
}

func (s *Store) ensureVectorMapping(ctx context.Context) error {
	body := []byte(fmt.Sprintf(`{"properties":{"embedding":{"type":"dense_vector","dims":%d,"index":true,"similarity":"cosine"}}}`, s.dims))
	path := fmt.Sprintf("/%s/_mapping", url.PathEscape(s.index))
	response, err := s.do(ctx, http.MethodPut, path, body)
	if err != nil {
		return fmt.Errorf("update knowledge vector mapping: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return statusError("update knowledge vector mapping", response)
	}
	return nil
}

func (s *Store) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")
	if s.username != "" {
		request.SetBasicAuth(s.username, s.password)
	}
	return s.client.Do(request)
}

func decodeResponse(response *http.Response, target any) error {
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	return decoder.Decode(target)
}

func statusError(action string, response *http.Response) error {
	if response == nil {
		return errors.New(action)
	}
	contents, _ := io.ReadAll(io.LimitReader(response.Body, 4<<10))
	return fmt.Errorf("%s: status %d: %s", action, response.StatusCode, strings.TrimSpace(string(contents)))
}

func documentID(title, content string) string {
	sum := sha256.Sum256([]byte(title + "\x00" + content))
	return hex.EncodeToString(sum[:8])
}

func embeddingText(title, content string) string {
	const maxRunes = 6000
	value := strings.TrimSpace(title) + "\n\n" + strings.TrimSpace(content)
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes])
}

func reciprocalRankFusion(rankingsA, rankingsB []SearchResult, limit int) []SearchResult {
	const rankConstant = 60.0
	type fusedItem struct {
		result SearchResult
		score  float64
	}
	items := make(map[string]*fusedItem, len(rankingsA)+len(rankingsB))
	add := func(results []SearchResult) {
		for rank, result := range results {
			item := items[result.Document.ID]
			if item == nil {
				item = &fusedItem{result: result}
				items[result.Document.ID] = item
			}
			item.score += 1 / (rankConstant + float64(rank+1))
		}
	}
	add(rankingsA)
	add(rankingsB)
	fused := make([]SearchResult, 0, len(items))
	for _, item := range items {
		item.result.Score = item.score
		fused = append(fused, item.result)
	}
	sort.SliceStable(fused, func(i, j int) bool { return fused[i].Score > fused[j].Score })
	if len(fused) > limit {
		fused = fused[:limit]
	}
	return fused
}
