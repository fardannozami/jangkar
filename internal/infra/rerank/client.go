// Package rerank calls a cross-encoder served by llama.cpp (`--reranking`).
package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	baseURL string
	http    *http.Client
}

func New(baseURL string) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: time.Minute}}
}

// Rerank returns one relevance score per document, in input order. Scores are
// raw logits: higher is more relevant, and unrelated text is clearly negative.
func (c *Client) Rerank(ctx context.Context, query string, docs []string) ([]float64, error) {
	payload, err := json.Marshal(map[string]any{"query": query, "documents": docs, "top_n": len(docs)})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/rerank", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rerank: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("rerank: %s: %s", resp.Status, bytes.TrimSpace(msg))
	}

	var out struct {
		Results []struct {
			Index int     `json:"index"`
			Score float64 `json:"relevance_score"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("rerank: decode: %w", err)
	}
	scores := make([]float64, len(docs))
	seen := make([]bool, len(docs))
	for _, r := range out.Results {
		if r.Index < 0 || r.Index >= len(docs) || seen[r.Index] {
			return nil, fmt.Errorf("rerank: unexpected index %d for %d documents", r.Index, len(docs))
		}
		scores[r.Index], seen[r.Index] = r.Score, true
	}
	if len(out.Results) != len(docs) {
		return nil, fmt.Errorf("rerank: got %d scores for %d documents", len(out.Results), len(docs))
	}
	return scores, nil
}
