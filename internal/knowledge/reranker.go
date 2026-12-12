package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"pilot/internal/ai/chat"
	"strings"
	"time"
)

type ModelReranker struct {
	Provider     chat.Provider
	SystemPrompt string
	Timeout      time.Duration
}

func (r ModelReranker) Rerank(ctx context.Context, query string, items []SearchResult) (map[string]float64, error) {
	if r.Provider == nil || strings.TrimSpace(r.SystemPrompt) == "" {
		return nil, errors.New("model reranker unavailable")
	}
	type candidate struct {
		ChunkID string `json:"chunk_id"`
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	candidates := make([]candidate, 0, len(items))
	allowed := map[string]bool{}
	for _, item := range items {
		content := []rune(item.Document.Content)
		if len(content) > 500 {
			content = content[:500]
		}
		candidates = append(candidates, candidate{item.Document.ChunkID, item.Document.Title, string(content)})
		allowed[item.Document.ChunkID] = true
	}
	body, _ := json.Marshal(map[string]any{"query": query, "candidates": candidates})
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	answer, err := r.Provider.Generate(ctx, []chat.Message{{Role: chat.RoleSystem, Content: r.SystemPrompt}, {Role: chat.RoleUser, Content: string(body)}})
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("reranker_timeout: %w", ctx.Err())
		}
		return nil, errors.New("reranker_upstream_error")
	}
	raw := strings.TrimSpace(answer)
	if strings.HasPrefix(raw, "```json\n") && strings.HasSuffix(raw, "```") {
		raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "```json\n"), "```"))
	}
	var scores []struct {
		ChunkID string   `json:"chunk_id"`
		Score   *float64 `json:"score"`
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&scores); err != nil {
		return nil, errors.New("invalid reranker JSON")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return nil, errors.New("trailing reranker output")
	}
	result := map[string]float64{}
	for _, score := range scores {
		if !allowed[score.ChunkID] || score.Score == nil || math.IsNaN(*score.Score) || math.IsInf(*score.Score, 0) || *score.Score < 0 || *score.Score > 1 {
			return nil, errors.New("invalid reranker candidate/score")
		}
		if _, ok := result[score.ChunkID]; ok {
			return nil, errors.New("duplicate reranker candidate")
		}
		result[score.ChunkID] = *score.Score
	}
	if len(result) != len(allowed) {
		return nil, errors.New("reranker omitted candidates")
	}
	return result, nil
}
