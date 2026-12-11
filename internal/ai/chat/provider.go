package chat

import "context"

const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

type Message struct {
	Role    string
	Content string
}

// Provider is the synchronous generation capability required by Chat HTTP.
// Its implementation may run a model directly or orchestrate an Agent loop.
type Provider interface {
	Generate(ctx context.Context, messages []Message) (string, error)
}
