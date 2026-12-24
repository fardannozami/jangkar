package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fardannozami/jangkar/internal/llm"
)

func TestChat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("path = %s", r.URL.Path)
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Model != "chat-m" || req.Stream || req.Think || req.Options["temperature"] != float64(0) ||
			req.Options["num_ctx"] == nil || string(req.Format) != `{"type":"object"}` {
			t.Errorf("unexpected request: %+v", req)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"role": "assistant", "content": "halo"},
		})
	}))
	defer srv.Close()

	got, err := New(srv.URL, "chat-m", "embed-m").Chat(context.Background(),
		[]llm.Message{{Role: llm.User, Content: "hai"}}, json.RawMessage(`{"type":"object"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got != "halo" {
		t.Errorf("got %q", got)
	}
}

func TestChatTruncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"message":{"role":"assistant","content":"{"},"done_reason":"length"}`))
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "x", "y").Chat(context.Background(), nil, nil); !errors.Is(err, llm.ErrTruncated) {
		t.Fatalf("err = %v, want ErrTruncated", err)
	}
}

func TestStripThink(t *testing.T) {
	cases := map[string]string{
		`{"a":1}`:                               `{"a":1}`,
		"<think>\n\n</think>\n\n{\"a\":1}":      `{"a":1}`,
		"<think>hmm, Pasal 5</think> {\"a\":1}": `{"a":1}`,
		"<think>unterminated":                   "<think>unterminated",
	}
	for in, want := range cases {
		if got := stripThink(in); got != want {
			t.Errorf("stripThink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEmbed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req embedRequest
		json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "embed-m" || len(req.Input) != 2 {
			t.Errorf("unexpected request: %+v", req)
		}
		json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float32{{0.1, 0.2}, {0.3, 0.4}}})
	}))
	defer srv.Close()

	got, err := New(srv.URL, "chat-m", "embed-m").Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1][1] != 0.4 {
		t.Errorf("got %v", got)
	}
}

func TestErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
	}))
	defer srv.Close()

	_, err := New(srv.URL, "x", "y").Embed(context.Background(), []string{"a"})
	if err == nil {
		t.Fatal("expected error")
	}
}
