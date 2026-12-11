package memory

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"pilot/internal/config"
	"pilot/pkg/types"
)

const shortTermPrefix = "pilot:memory:short:"

const shortTermLockStripes = 256

var shortTermLocks [shortTermLockStripes]sync.Mutex

type JSONStore interface {
	SetJSON(ctx context.Context, key string, value any, expiration time.Duration) error
	GetJSON(ctx context.Context, key string, destination any) error
	DeleteKeys(ctx context.Context, keys ...string) error
}

type ShortTermMemory struct {
	store       JSONStore
	ttl         time.Duration
	maxMessages int
}

func NewShortTermMemory(store JSONStore, cfg config.RedisMemoryConfig) *ShortTermMemory {
	return &ShortTermMemory{
		store: store, ttl: time.Duration(cfg.TTLSeconds) * time.Second, maxMessages: cfg.MaxMessages,
	}
}

func (m *ShortTermMemory) SaveMessage(ctx context.Context, userID, sessionID string, message types.ChatMessage) error {
	key := memoryKey(userID, sessionID)
	lock := memoryLock(key)
	lock.Lock()
	defer lock.Unlock()

	messages, err := m.getByKey(ctx, key)
	if err != nil {
		return fmt.Errorf("load short-term memory: %w", err)
	}
	if message.Timestamp.IsZero() {
		message.Timestamp = time.Now().UTC()
	}
	messages = append(messages, message)
	if len(messages) > m.maxMessages {
		messages = messages[len(messages)-m.maxMessages:]
	}
	if err := m.store.SetJSON(ctx, key, messages, m.ttl); err != nil {
		return fmt.Errorf("save short-term memory: %w", err)
	}
	return nil
}

func (m *ShortTermMemory) GetMessages(ctx context.Context, userID, sessionID string) ([]types.ChatMessage, error) {
	key := memoryKey(userID, sessionID)
	lock := memoryLock(key)
	lock.Lock()
	defer lock.Unlock()
	return m.getByKey(ctx, key)
}

func (m *ShortTermMemory) ClearMemory(ctx context.Context, userID, sessionID string) error {
	key := memoryKey(userID, sessionID)
	lock := memoryLock(key)
	lock.Lock()
	defer lock.Unlock()
	return m.store.DeleteKeys(ctx, key)
}

func (m *ShortTermMemory) getByKey(ctx context.Context, key string) ([]types.ChatMessage, error) {
	var messages []types.ChatMessage
	if err := m.store.GetJSON(ctx, key, &messages); err != nil {
		if errors.Is(err, goredis.Nil) {
			return []types.ChatMessage{}, nil
		}
		return nil, err
	}
	if len(messages) > m.maxMessages {
		messages = messages[len(messages)-m.maxMessages:]
	}
	return messages, nil
}

func memoryKey(userID, sessionID string) string {
	return fmt.Sprintf("%s%s:%s", shortTermPrefix, userID, sessionID)
}

func memoryLock(key string) *sync.Mutex {
	hash := uint32(2166136261)
	for i := 0; i < len(key); i++ {
		hash ^= uint32(key[i])
		hash *= 16777619
	}
	return &shortTermLocks[hash%shortTermLockStripes]
}
