package memory

import (
	"context"
	"errors"
	"pilot/internal/config"
	"pilot/pkg/types"
	"strings"
	"testing"
	"time"
)

type shortContextStub struct {
	messages []types.ChatMessage
	err      error
	delay    time.Duration
}

func (s shortContextStub) GetMessages(ctx context.Context, _, _ string) ([]types.ChatMessage, error) {
	select {
	case <-time.After(s.delay):
		return s.messages, s.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type longContextStub struct {
	messages []ConversationHistory
	err      error
	delay    time.Duration
}

func (s longContextStub) GetSessionHistory(ctx context.Context, _, _ string, _ int) ([]ConversationHistory, error) {
	select {
	case <-time.After(s.delay):
		return s.messages, s.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestContextColdRecoveryAndPartialFailures(t *testing.T) {
	sql := longContextStub{messages: []ConversationHistory{{Role: "user", Content: "口令 123"}, {Role: "assistant", Content: "记住了"}}}
	for _, redis := range []shortContextStub{{}, {err: errors.New("offline")}, {delay: time.Second}} {
		started := time.Now()
		loaded, err := LoadSessionContext(context.Background(), redis, sql, "u", "s", 50*time.Millisecond, 20, 1000)
		if err != nil || len(loaded.Messages) != 2 || loaded.Messages[0].Content != "口令 123" || time.Since(started) > 500*time.Millisecond {
			t.Fatalf("cold context %+v %v", loaded, err)
		}
	}
	if _, err := LoadSessionContext(context.Background(), shortContextStub{err: errors.New("offline")}, longContextStub{err: errors.New("offline")}, "u", "s", time.Second, 20, 1000); err == nil {
		t.Fatal("both failures hidden")
	}
}

func TestContextPreservesRepeatedMessagesAndBoundsContent(t *testing.T) {
	rows := []ConversationHistory{{Role: "user", Content: "继续"}, {Role: "assistant", Content: "结果"}, {Role: "user", Content: "继续"}, {Role: "assistant", Content: "结果"}}
	redis := []types.ChatMessage{{Role: "user", Content: "继续"}, {Role: "assistant", Content: "结果"}}
	loaded, err := LoadSessionContext(context.Background(), shortContextStub{messages: redis}, longContextStub{messages: rows}, "u", "s", time.Second, 20, 1000)
	if err != nil || len(loaded.Messages) != 4 {
		t.Fatalf("valid repeated turns collapsed: %+v", loaded)
	}
	loaded, err = LoadSessionContext(context.Background(), shortContextStub{messages: []types.ChatMessage{{Role: "user", Content: strings.Repeat("汉", 100)}}}, nil, "u", "s", time.Second, 20, 20)
	if err != nil || len(loaded.Messages) != 1 || len([]rune(loaded.Messages[0].Content)) != 20 {
		t.Fatal("history content budget not enforced")
	}
}

type failedSummarizer struct{}

func (failedSummarizer) Summarize(context.Context, string, []types.ChatMessage, int) (string, error) {
	return "", errors.New("offline")
}
func TestSummaryIsSeparateBoundedAndLegacyCompatible(t *testing.T) {
	store := newMemoryJSONStore()
	legacy := []types.ChatMessage{{Role: "user", Content: "legacy"}}
	store.SetJSON(context.Background(), memoryKey("u", "s"), legacy, time.Minute)
	m := NewShortTermMemory(store, config.RedisMemoryConfig{TTLSeconds: 60, MaxMessages: 2, SummaryRunes: 256})
	m.SetSummarizer(failedSummarizer{})
	for _, text := range []string{"two", "three", "four", "five"} {
		if err := m.SaveMessage(context.Background(), "u", "s", types.ChatMessage{Role: "user", Content: text}); err != nil {
			t.Fatal(err)
		}
	}
	state, err := m.GetContext(context.Background(), "u", "s")
	if err != nil || len(state.Messages) != 2 || state.Messages[0].Content != "four" || !strings.Contains(state.Summary, "legacy") || strings.Count(state.Summary, "legacy") != 1 || len([]rune(state.Summary)) > 256 {
		t.Fatalf("state %+v %v", state, err)
	}
}
