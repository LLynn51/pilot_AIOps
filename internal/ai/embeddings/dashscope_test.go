package embeddings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"pilot/internal/config"
)

func TestDashScopeEmbeddingProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		var payload struct {
			Model string `json:"model"`
			Input struct {
				Texts []string `json:"texts"`
			} `json:"input"`
			Parameters struct {
				Dimension int    `json:"dimension"`
				TextType  string `json:"text_type"`
			} `json:"parameters"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if payload.Model != "text-embedding-v3" || payload.Parameters.Dimension != 3 || payload.Parameters.TextType != "query" {
			t.Errorf("payload = %+v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output":{"embeddings":[{"text_index":0,"embedding":[0.1,0.2,0.3]}]}}`))
	}))
	defer server.Close()

	embedder, err := NewDashScope(config.EmbeddingConfig{
		APIKey: "test-key", BaseURL: server.URL, Model: "text-embedding-v3", Dimensions: 3, TimeoutSeconds: 2,
	})
	if err != nil {
		t.Fatalf("NewDashScope() error = %v", err)
	}
	vector, err := embedder.EmbedQuery(context.Background(), "latency")
	if err != nil {
		t.Fatalf("EmbedQuery() error = %v", err)
	}
	if len(vector) != 3 || vector[2] != 0.3 {
		t.Fatalf("vector = %v", vector)
	}
}

func TestDashScopeValidatesConfig(t *testing.T) {
	if _, err := NewDashScope(config.EmbeddingConfig{}); err == nil {
		t.Fatal("NewDashScope() error = nil")
	}
}
