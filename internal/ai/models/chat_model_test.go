package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"pilot/internal/ai/chat"
	"pilot/internal/config"
)

func TestNewChatModelRequiresAPIKey(t *testing.T) {
	_, err := NewChatModel(context.Background(), config.ModelConfig{
		BaseURL:   "https://example.com/v1",
		Model:     "test-model",
		MaxTokens: 100,
	})
	if err == nil || !strings.Contains(err.Error(), "api_key is required") {
		t.Fatalf("NewChatModel() error = %v", err)
	}
}

func TestChatModelGenerateUsesOpenAICompatibleProtocol(t *testing.T) {
	var requestSeen atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("request path = %q", r.URL.Path)
		}
		var payload struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if payload.Model != "test-model" || len(payload.Messages) != 2 {
			t.Errorf("unexpected request payload: %+v", payload)
		}
		if len(payload.Messages) == 2 && (payload.Messages[0].Role != "system" || payload.Messages[1].Content != "hello") {
			t.Errorf("unexpected messages: %+v", payload.Messages)
		}
		requestSeen.Store(true)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
          "id":"chatcmpl-test",
          "object":"chat.completion",
          "created":1,
          "model":"test-model",
          "choices":[{"index":0,"message":{"role":"assistant","content":"verified answer"},"finish_reason":"stop"}],
          "usage":{"prompt_tokens":8,"completion_tokens":2,"total_tokens":10}
        }`))
	}))
	defer server.Close()

	model, err := NewChatModel(context.Background(), config.ModelConfig{
		APIKey:      "test-key",
		BaseURL:     server.URL + "/v1",
		Model:       "test-model",
		Temperature: 0.2,
		MaxTokens:   100,
	})
	if err != nil {
		t.Fatalf("NewChatModel() error = %v", err)
	}
	answer, err := model.Generate(context.Background(), []chat.Message{{Role: chat.RoleUser, Content: "hello"}})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if !requestSeen.Load() || answer != "verified answer" {
		t.Fatalf("request seen = %v, answer = %q", requestSeen.Load(), answer)
	}
}

func TestChatModelRejectsUnknownRole(t *testing.T) {
	model := &ChatModel{}
	_, err := model.Generate(context.Background(), []chat.Message{{Role: "tool", Content: "result"}})
	if err == nil || !strings.Contains(err.Error(), "unsupported chat role") {
		t.Fatalf("Generate() error = %v", err)
	}
}

func TestNewChatModelValidatesParametersBeforeCreatingClient(t *testing.T) {
	_, err := NewChatModel(context.Background(), config.ModelConfig{
		APIKey:      "test-key",
		BaseURL:     "https://example.com/v1",
		Model:       "test-model",
		Temperature: 3,
		MaxTokens:   100,
	})
	if err == nil || !strings.Contains(err.Error(), "temperature") {
		t.Fatalf("NewChatModel() error = %v", err)
	}
}
