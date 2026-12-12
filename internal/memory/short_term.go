package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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
	SetJSON(context.Context, string, any, time.Duration) error
	GetJSON(context.Context, string, any) error
	DeleteKeys(context.Context, ...string) error
}
type atomicJSONStore interface {
	UpdateJSON(context.Context, string, time.Duration, func(json.RawMessage) (any, error)) error
}
type SessionContext struct {
	Messages []types.ChatMessage `json:"messages"`
	Summary  string              `json:"summary,omitempty"`
}
type Summarizer interface {
	Summarize(context.Context, string, []types.ChatMessage, int) (string, error)
}
type ShortTermMemory struct {
	store                     JSONStore
	ttl                       time.Duration
	maxMessages, summaryRunes int
	summarizer                Summarizer
}

func NewShortTermMemory(store JSONStore, cfg config.RedisMemoryConfig) *ShortTermMemory {
	budget := cfg.SummaryRunes
	if budget <= 0 {
		budget = 3000
	}
	return &ShortTermMemory{store: store, ttl: time.Duration(cfg.TTLSeconds) * time.Second, maxMessages: max(1, cfg.MaxMessages), summaryRunes: budget}
}

// SetSummarizer allows an application-specific summarizer; deterministic extraction is the fallback.
// Configure before serving concurrent requests.
func (m *ShortTermMemory) SetSummarizer(s Summarizer) { m.summarizer = s }
func decodeSession(raw json.RawMessage) (SessionContext, error) {
	state := SessionContext{Messages: make([]types.ChatMessage, 0)}
	if len(raw) == 0 || string(raw) == "null" {
		return state, nil
	}
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		if err := json.Unmarshal(raw, &state.Messages); err != nil {
			return state, err
		}
		return state, nil
	}
	err := json.Unmarshal(raw, &state)
	return state, err
}
func (m *ShortTermMemory) SaveMessage(ctx context.Context, user, session string, message types.ChatMessage) error {
	key := memoryKey(user, session)
	lock := memoryLock(key)
	lock.Lock()
	defer lock.Unlock()
	if message.Timestamp.IsZero() {
		message.Timestamp = time.Now().UTC()
	}
	update := func(raw json.RawMessage) (any, error) {
		state, err := decodeSession(raw)
		if err != nil {
			return nil, err
		}
		state.Messages = append(state.Messages, message)
		if excess := len(state.Messages) - m.maxMessages; excess > 0 {
			evicted := state.Messages[:excess]
			summary := ""
			if m.summarizer != nil {
				summaryCtx, cancel := context.WithTimeout(ctx, time.Second)
				summary, err = m.summarizer.Summarize(summaryCtx, state.Summary, evicted, m.summaryRunes)
				cancel()
			}
			if strings.TrimSpace(summary) == "" || err != nil {
				summary = extractSummary(state.Summary, evicted, m.summaryRunes)
			}
			state.Summary = tailRunes(summary, m.summaryRunes)
			state.Messages = state.Messages[excess:]
		}
		return state, nil
	}
	if store, ok := m.store.(atomicJSONStore); ok {
		return store.UpdateJSON(ctx, key, m.ttl, update)
	}
	var raw json.RawMessage
	err := m.store.GetJSON(ctx, key, &raw)
	if err != nil && !errors.Is(err, goredis.Nil) {
		return fmt.Errorf("load memory: %w", err)
	}
	next, err := update(raw)
	if err != nil {
		return err
	}
	return m.store.SetJSON(ctx, key, next, m.ttl)
}
func extractSummary(previous string, evicted []types.ChatMessage, budget int) string {
	var b strings.Builder
	b.WriteString(previous)
	for _, message := range evicted {
		text := []rune(strings.TrimSpace(message.Content))
		if len(text) > 240 {
			text = text[:240]
		}
		b.WriteString("\n")
		b.WriteString(message.Role)
		b.WriteString(": ")
		b.WriteString(string(text))
	}
	return tailRunes(strings.TrimSpace(b.String()), budget)
}
func tailRunes(s string, budget int) string {
	runes := []rune(s)
	if len(runes) > budget {
		return string(runes[len(runes)-budget:])
	}
	return s
}
func (m *ShortTermMemory) GetContext(ctx context.Context, user, session string) (SessionContext, error) {
	key := memoryKey(user, session)
	lock := memoryLock(key)
	lock.Lock()
	defer lock.Unlock()
	var raw json.RawMessage
	if err := m.store.GetJSON(ctx, key, &raw); err != nil {
		if errors.Is(err, goredis.Nil) {
			return SessionContext{Messages: []types.ChatMessage{}}, nil
		}
		return SessionContext{}, err
	}
	state, err := decodeSession(raw)
	if len(state.Messages) > m.maxMessages {
		state.Messages = state.Messages[len(state.Messages)-m.maxMessages:]
	}
	state.Summary = tailRunes(state.Summary, m.summaryRunes)
	return state, err
}
func (m *ShortTermMemory) GetMessages(ctx context.Context, user, session string) ([]types.ChatMessage, error) {
	state, err := m.GetContext(ctx, user, session)
	return state.Messages, err
}
func (m *ShortTermMemory) ClearMemory(ctx context.Context, user, session string) error {
	key := memoryKey(user, session)
	lock := memoryLock(key)
	lock.Lock()
	defer lock.Unlock()
	return m.store.DeleteKeys(ctx, key)
}
func memoryKey(user, session string) string { return shortTermPrefix + user + ":" + session }
func memoryLock(key string) *sync.Mutex {
	var hash uint32 = 2166136261
	for i := 0; i < len(key); i++ {
		hash ^= uint32(key[i])
		hash *= 16777619
	}
	return &shortTermLocks[hash%shortTermLockStripes]
}
