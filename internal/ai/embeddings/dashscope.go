package embeddings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	einoembedding "github.com/cloudwego/eino/components/embedding"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"pilot/internal/config"
)

type DashScope struct {
	observer interface {
		RecordEmbedding(string, time.Duration, error)
	}
	apiKey     string
	baseURL    string
	model      string
	dimensions int
	client     *http.Client
}

func (e *DashScope) SetObserver(observer interface {
	RecordEmbedding(string, time.Duration, error)
}) {
	e.observer = observer
}

var _ einoembedding.Embedder = (*DashScope)(nil)

func NewDashScope(cfg config.EmbeddingConfig) (*DashScope, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("llm.embedding_model.api_key is required (set DASHSCOPE_API_KEY)")
	}
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Model) == "" {
		return nil, errors.New("llm.embedding_model base_url and model are required")
	}
	if cfg.Dimensions <= 0 || cfg.TimeoutSeconds <= 0 {
		return nil, errors.New("llm.embedding_model dimensions and timeout must be greater than zero")
	}
	return &DashScope{
		apiKey: cfg.APIKey, baseURL: cfg.BaseURL, model: cfg.Model, dimensions: cfg.Dimensions,
		client: &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second},
	}, nil
}

// EmbedStrings implements Eino's embedding.Embedder interface.
func (e *DashScope) EmbedStrings(ctx context.Context, texts []string, _ ...einoembedding.Option) ([][]float64, error) {
	return e.embed(ctx, texts, "document")
}

func (e *DashScope) EmbedDocuments(ctx context.Context, texts []string) ([][]float64, error) {
	return e.embed(ctx, texts, "document")
}

func (e *DashScope) EmbedQuery(ctx context.Context, text string) ([]float64, error) {
	vectors, err := e.embed(ctx, []string{text}, "query")
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (e *DashScope) embed(ctx context.Context, texts []string, textType string) (output [][]float64, err error) {
	started := time.Now()
	defer func() {
		if e.observer != nil {
			e.observer.RecordEmbedding(e.model, time.Since(started), err)
		}
	}()
	ctx, span := otel.Tracer("pilot/embedding").Start(ctx, "embedding."+textType)
	defer span.End()
	span.SetAttributes(
		attribute.String("gen_ai.operation.name", "embeddings"),
		attribute.String("gen_ai.request.model", e.model),
		attribute.String("gen_ai.embedding.text_type", textType),
		attribute.Int("gen_ai.embedding.input_count", len(texts)),
		attribute.Int("gen_ai.embedding.dimensions", e.dimensions),
	)
	if len(texts) == 0 {
		return nil, errors.New("embedding texts are empty")
	}
	for _, text := range texts {
		if strings.TrimSpace(text) == "" {
			return nil, errors.New("embedding text is empty")
		}
	}
	payload := map[string]any{
		"model":      e.model,
		"input":      map[string]any{"texts": texts},
		"parameters": map[string]any{"dimension": e.dimensions, "text_type": textType},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode embedding request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create embedding request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+e.apiKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := e.client.Do(request)
	if err != nil {
		span.SetStatus(codes.Error, "embedding request failed")
		return nil, fmt.Errorf("call DashScope embedding: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		span.SetStatus(codes.Error, "embedding upstream error")
		return nil, fmt.Errorf("call DashScope embedding: status %d", response.StatusCode)
	}
	var result struct {
		Output struct {
			Embeddings []struct {
				Index     int       `json:"text_index"`
				Embedding []float64 `json:"embedding"`
			} `json:"embeddings"`
		} `json:"output"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode DashScope embedding: %w", err)
	}
	if len(result.Output.Embeddings) != len(texts) {
		return nil, fmt.Errorf("embedding count = %d, want %d", len(result.Output.Embeddings), len(texts))
	}
	vectors := make([][]float64, len(texts))
	seen := make([]bool, len(texts))
	for _, item := range result.Output.Embeddings {
		if item.Index < 0 || item.Index >= len(vectors) || len(item.Embedding) != e.dimensions || seen[item.Index] {
			return nil, errors.New("DashScope returned an invalid embedding")
		}
		vectors[item.Index] = item.Embedding
		seen[item.Index] = true
	}
	return vectors, nil
}
