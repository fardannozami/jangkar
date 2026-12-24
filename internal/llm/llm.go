// Package llm defines the model interfaces the rest of Jangkar depends on,
// so the provider (local Ollama, a hosted API) is a configuration choice.
package llm

import (
	"context"
	"encoding/json"
	"errors"
)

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

// ErrTruncated means the reply hit the output token limit and is incomplete.
var ErrTruncated = errors.New("model reply was truncated")

type ChatModel interface {
	// Chat returns the assistant reply. Implementations decode
	// deterministically (temperature 0): legal answers must be repeatable.
	// A non-nil schema constrains the reply to that JSON Schema.
	Chat(ctx context.Context, msgs []Message, schema json.RawMessage) (string, error)
}

type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Reranker scores each document against the query, in input order.
type Reranker interface {
	Rerank(ctx context.Context, query string, docs []string) ([]float64, error)
}
