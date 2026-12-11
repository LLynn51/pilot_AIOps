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
}

func NewStore(ctx context.Context, cfg config.ElasticsearchConfig) (*Store, error) {
	store := &Store{
		baseURL:  strings.TrimRight(cfg.Addresses[0], "/"),
		username: cfg.Username,
		password: cfg.Password,
		index:    cfg.KnowledgeIndex,
		client:   &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second},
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

	body, err := json.Marshal(document)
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
	payload := map[string]any{
		"size": limit,
		"query": map[string]any{
			"multi_match": map[string]any{
				"query":  query,
				"fields": []string{"title^3", "content", "source^2"},
				"type":   "best_fields",
			},
		},
	}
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
		return nil
	}
	if response.StatusCode != http.StatusNotFound {
		err := statusError("inspect knowledge index", response)
		response.Body.Close()
		return err
	}
	response.Body.Close()

	mapping := []byte(`{
  "mappings": {
    "dynamic": "strict",
    "properties": {
      "id": {"type": "keyword"},
      "title": {"type": "text"},
      "content": {"type": "text"},
      "source": {"type": "keyword"},
      "metadata": {"type": "object", "enabled": false},
      "updated_at": {"type": "date"}
    }
  }
}`)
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
