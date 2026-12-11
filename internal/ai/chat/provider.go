package chat

import "context"

// Provider is the smallest synchronous model capability required by Chat HTTP.
// Streaming and tool calling will extend the application through separate APIs.
type Provider interface {
	Generate(ctx context.Context, query string) (string, error)
}
