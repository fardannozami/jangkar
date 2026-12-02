// Package llm defines the model interfaces the rest of Jangkar depends on,
// so the provider (local Ollama, a hosted API) is a configuration choice.
package llm

import "context"

type Role string

const (
	System    Role = "system"
	User      Role = "user"
	Assistant Role = "assistant"
)

type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

type ChatModel interface {
	// Chat returns the assistant reply. Implementations decode
	// deterministically (temperature 0): legal answers must be repeatable.
	Chat(ctx context.Context, msgs []Message) (string, error)
}

type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}
