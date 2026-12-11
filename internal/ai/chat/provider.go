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

// Provider is the smallest synchronous model capability required by Chat HTTP.
// Streaming and tool calling will extend the application through separate APIs.
type Provider interface {
	Generate(ctx context.Context, messages []Message) (string, error)
}
