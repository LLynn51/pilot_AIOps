package memory

import (
	"context"
	"errors"
	"sort"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"pilot/pkg/types"
)

type ShortContextSource interface {
	GetMessages(context.Context, string, string) ([]types.ChatMessage, error)
}
type LongContextSource interface {
	GetSessionHistory(context.Context, string, string, int) ([]ConversationHistory, error)
}
type LoadedContext struct {
	Messages    []types.ChatMessage
	Summary     string
	Limitations []string
}

// LoadSessionContext prefetches bounded short/long context in parallel. A timed out branch
// cannot delay the request or prevent the other source from being used.
func LoadSessionContext(ctx context.Context, short ShortContextSource, long LongContextSource, user, session string, timeout time.Duration, maxMessages, maxRunes int) (LoadedContext, error) {
	ctx, span := otel.Tracer("pilot/context").Start(ctx, "context.prefetch")
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type result struct {
		name  string
		state SessionContext
		err   error
	}
	out := make(chan result, 2)
	count := 0
	if short != nil {
		count++
		go func() {
			var state SessionContext
			var err error
			if source, ok := short.(interface {
				GetContext(context.Context, string, string) (SessionContext, error)
			}); ok {
				state, err = source.GetContext(ctx, user, session)
			} else {
				state.Messages, err = short.GetMessages(ctx, user, session)
			}
			out <- result{"redis", state, err}
		}()
	}
	if long != nil {
		count++
		go func() {
			rows, err := long.GetSessionHistory(ctx, user, session, maxMessages)
			state := SessionContext{}
			for _, row := range rows {
				state.Messages = append(state.Messages, types.ChatMessage{Role: row.Role, Content: row.Content, Timestamp: row.CreatedAt})
			}
			out <- result{"mysql", state, err}
		}()
	}
	loaded := LoadedContext{Limitations: []string{}}
	states := map[string]SessionContext{}
	received := map[string]bool{}
	success := 0
loop:
	for range count {
		select {
		case r := <-out:
			received[r.name] = true
			if r.err != nil {
				loaded.Limitations = append(loaded.Limitations, r.name+" unavailable")
			} else {
				success++
				states[r.name] = r.state
			}
		case <-ctx.Done():
			break loop
		}
	}
	for name, enabled := range map[string]bool{"redis": short != nil, "mysql": long != nil} {
		if enabled && !received[name] {
			loaded.Limitations = append(loaded.Limitations, name+" timeout")
		}
	}
	if count > 0 && success == 0 {
		return loaded, errors.New("all session context sources unavailable")
	}
	loaded.Summary = states["redis"].Summary
	loaded.Messages = mergeHistory(states["mysql"].Messages, states["redis"].Messages)
	sort.Strings(loaded.Limitations)
	if len(loaded.Messages) > maxMessages {
		loaded.Messages = loaded.Messages[len(loaded.Messages)-maxMessages:]
	}
	// Keep the most recent contiguous suffix, with a strict shared content budget.
	remaining := maxRunes
	start := len(loaded.Messages)
	for i := len(loaded.Messages) - 1; i >= 0; i-- {
		size := len([]rune(loaded.Messages[i].Content))
		if size > remaining {
			if start == len(loaded.Messages) {
				message := loaded.Messages[i]
				message.Content = tailRunes(message.Content, remaining)
				loaded.Messages = []types.ChatMessage{message}
				start = 0
			}
			break
		}
		remaining -= size
		start = i
	}
	loaded.Messages = loaded.Messages[start:]
	span.SetAttributes(attribute.Int("pilot.context.messages", len(loaded.Messages)), attribute.Int("pilot.context.limitations", len(loaded.Limitations)))
	return loaded, nil
}

// Match overlapping SEQUENCES, never a global set of message text. Repeated utterances remain valid turns.
func mergeHistory(sql, redis []types.ChatMessage) []types.ChatMessage {
	if len(sql) == 0 {
		return redis
	}
	if len(redis) == 0 {
		return sql
	}
	equal := func(a, b types.ChatMessage) bool { return a.Role == b.Role && a.Content == b.Content }
	overlap := func(a, b []types.ChatMessage) int {
		for size := min(len(a), len(b)); size > 0; size-- {
			ok := true
			for i := 0; i < size; i++ {
				if !equal(a[len(a)-size+i], b[i]) {
					ok = false
					break
				}
			}
			if ok {
				return size
			}
		}
		return 0
	}
	if n := overlap(sql, redis); n > 0 {
		return append(append([]types.ChatMessage{}, sql...), redis[n:]...)
	}
	if n := overlap(redis, sql); n > 0 {
		return append(append([]types.ChatMessage{}, redis...), sql[n:]...)
	}
	// Divergent sources cannot be safely text-deduplicated. Prefer the durable recent history.
	return sql
}
