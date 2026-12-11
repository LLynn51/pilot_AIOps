package memory

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"pilot/internal/config"
	"pilot/pkg/types"
)

type memoryJSONStore struct {
	mu     sync.Mutex
	values map[string][]byte
}

func newMemoryJSONStore() *memoryJSONStore {
	return &memoryJSONStore{values: make(map[string][]byte)}
}

func (s *memoryJSONStore) SetJSON(_ context.Context, key string, value any, _ time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.values[key] = data
	s.mu.Unlock()
	return nil
}

func (s *memoryJSONStore) GetJSON(_ context.Context, key string, destination any) error {
	s.mu.Lock()
	data, ok := s.values[key]
	s.mu.Unlock()
	if !ok {
		return goredis.Nil
	}
	return json.Unmarshal(data, destination)
}

func (s *memoryJSONStore) DeleteKeys(_ context.Context, keys ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		delete(s.values, key)
	}
	return nil
}

func TestShortTermMemoryKeepsRecentMessages(t *testing.T) {
	memory := NewShortTermMemory(newMemoryJSONStore(), config.RedisMemoryConfig{TTLSeconds: 60, MaxMessages: 2})
	ctx := context.Background()
	for _, content := range []string{"one", "two", "three"} {
		if err := memory.SaveMessage(ctx, "u", "s", types.ChatMessage{Role: "user", Content: content}); err != nil {
			t.Fatalf("SaveMessage() error = %v", err)
		}
	}
	messages, err := memory.GetMessages(ctx, "u", "s")
	if err != nil {
		t.Fatalf("GetMessages() error = %v", err)
	}
	if len(messages) != 2 || messages[0].Content != "two" || messages[1].Content != "three" {
		t.Fatalf("messages = %+v", messages)
	}
	if messages[0].Timestamp.IsZero() || messages[1].Timestamp.IsZero() {
		t.Fatal("timestamps were not populated")
	}
}

func TestShortTermMemoryClear(t *testing.T) {
	memory := NewShortTermMemory(newMemoryJSONStore(), config.RedisMemoryConfig{TTLSeconds: 60, MaxMessages: 2})
	ctx := context.Background()
	if err := memory.SaveMessage(ctx, "u", "s", types.ChatMessage{Role: "user", Content: "one"}); err != nil {
		t.Fatalf("SaveMessage() error = %v", err)
	}
	if err := memory.ClearMemory(ctx, "u", "s"); err != nil {
		t.Fatalf("ClearMemory() error = %v", err)
	}
	messages, err := memory.GetMessages(ctx, "u", "s")
	if err != nil || len(messages) != 0 {
		t.Fatalf("messages = %+v, error = %v", messages, err)
	}
}
