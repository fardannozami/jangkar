// Package ollama implements llm.ChatModel and llm.Embedder over the Ollama
// HTTP API.
package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fardannozami/jangkar/internal/llm"
)

type Client struct {
	baseURL    string
	chatModel  string
	embedModel string
	http       *http.Client
}

func New(baseURL, chatModel, embedModel string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		chatModel:  chatModel,
		embedModel: embedModel,
		// Local CPU/GPU inference can be slow; per-call deadlines come from ctx.
		http: &http.Client{Timeout: 5 * time.Minute},
	}
}

var (
	_ llm.ChatModel = (*Client)(nil)
	_ llm.Embedder  = (*Client)(nil)
)

type chatRequest struct {
	Model    string         `json:"model"`
	Messages []llm.Message  `json:"messages"`
	Stream   bool           `json:"stream"`
	Think    bool           `json:"think"`
	Options  map[string]any `json:"options"`
	// Format is a JSON Schema that constrains decoding.
	Format json.RawMessage `json:"format,omitempty"`
}

type chatResponse struct {
	Message    llm.Message `json:"message"`
	DoneReason string      `json:"done_reason"`
}

const (
	// Ollama silently drops the start of prompts longer than num_ctx, which
	// would remove the system prompt. The answer package bounds the prompt to fit.
	numCtx     = 8192
	numPredict = 1024
)

func (c *Client) Chat(ctx context.Context, msgs []llm.Message, schema json.RawMessage) (string, error) {
	var out chatResponse
	err := c.post(ctx, "/api/chat", chatRequest{
		Model:    c.chatModel,
		Messages: msgs,
		// Qwen3 is a hybrid reasoning model; the fine-tune is trained without
		// thinking, so reasoning would only add latency on CPU.
		Think:   false,
		Options: map[string]any{"temperature": 0, "seed": 1, "num_ctx": numCtx, "num_predict": numPredict},
		Format:  schema,
	}, &out)
	if err != nil {
		return "", err
	}
	if out.DoneReason == "length" {
		return "", llm.ErrTruncated
	}
	return stripThink(out.Message.Content), nil
}

// stripThink drops a leading <think>...</think> block. Ollama only separates
// reasoning for templates it recognises, and a GGUF pulled from Hugging Face
// may not be one, so the block can arrive inside the answer and break JSON.
func stripThink(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<think>") {
		return s
	}
	if _, after, ok := strings.Cut(t, "</think>"); ok {
		return strings.TrimSpace(after)
	}
	return s
}

type embedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embedResponse struct {
	Embeddings [][]float32 `json:"embeddings"`
}

func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	var out embedResponse
	if err := c.post(ctx, "/api/embed", embedRequest{Model: c.embedModel, Input: texts}, &out); err != nil {
		return nil, err
	}
	if len(out.Embeddings) != len(texts) {
		return nil, fmt.Errorf("ollama embed: got %d vectors for %d inputs", len(out.Embeddings), len(texts))
	}
	return out.Embeddings, nil
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("ollama %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("ollama %s: %s: %s", path, resp.Status, bytes.TrimSpace(msg))
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("ollama %s: decode: %w", path, err)
	}
	return nil
}
