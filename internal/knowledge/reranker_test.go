package knowledge

import (
	"context"
	"errors"
	"pilot/internal/ai/chat"
	"testing"
	"time"
)

type rankProvider string

type waitingRankProvider struct{}

func (waitingRankProvider) Generate(ctx context.Context, _ []chat.Message) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}
func TestModelRerankerHonorsConfiguredAndParentDeadlines(t *testing.T) {
	for _, parentTimeout := range []time.Duration{time.Second, time.Millisecond} {
		ctx, cancel := context.WithTimeout(context.Background(), parentTimeout)
		started := time.Now()
		_, err := (ModelReranker{Provider: waitingRankProvider{}, SystemPrompt: "system", Timeout: 20 * time.Millisecond}).Rerank(ctx, "query", []SearchResult{{Document: Document{ChunkID: "a"}}})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 300*time.Millisecond {
			t.Fatalf("deadline not honored: %v", err)
		}
	}
}

func (p rankProvider) Generate(context.Context, []chat.Message) (string, error) {
	return string(p), nil
}
func TestModelRerankerRejectsFabricatedDuplicateAndMissingIDs(t *testing.T) {
	items := []SearchResult{{Document: Document{ChunkID: "a"}}, {Document: Document{ChunkID: "b"}}}
	for _, answer := range []string{`[{"chunk_id":"fake","score":0.9}]`, `[{"chunk_id":"a","score":0.9}]`, `[{"chunk_id":"a","score":0.2},{"chunk_id":"a","score":0.8}]`, `[{"chunk_id":"a","score":3},{"chunk_id":"b","score":0.4}]`, `[{"chunk_id":"a","score":0.2},{"chunk_id":"b"}]`} {
		if _, err := (ModelReranker{Provider: rankProvider(answer), SystemPrompt: "system"}).Rerank(context.Background(), "query", items); err == nil {
			t.Fatal("accepted malformed ranking", answer)
		}
	}
	scores, err := (ModelReranker{Provider: rankProvider(`[{"chunk_id":"a","score":0.3},{"chunk_id":"b","score":0.8}]`), SystemPrompt: "system"}).Rerank(context.Background(), "query", items)
	if err != nil || scores["b"] != .8 {
		t.Fatal("valid ranking rejected")
	}
	store, _, _ := newFixture(t)
	store.rag.RerankerMode = "model"
	store.SetReranker(ModelReranker{Provider: rankProvider(`[]`), SystemPrompt: "system"})
	if _, err = store.Upsert(context.Background(), Document{Title: "A", Content: "B"}); err != nil {
		t.Fatal(err)
	}
	report, err := store.SearchDetailed(context.Background(), "B", 5)
	if err != nil || !report.Degraded || len(report.Items) != 1 {
		t.Fatal("model failure did not fall back to lexical")
	}
}
