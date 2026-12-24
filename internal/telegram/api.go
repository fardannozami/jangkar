package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type user struct {
	ID       int64  `json:"id"`
	IsBot    bool   `json:"is_bot"`
	Username string `json:"username"`
}

type chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // private, group, supergroup, channel
}

type message struct {
	ID       int64  `json:"message_id"`
	ThreadID int64  `json:"message_thread_id"`
	IsTopic  bool   `json:"is_topic_message"`
	From     *user  `json:"from"`
	Chat     chat   `json:"chat"`
	Text     string `json:"text"`
}

type update struct {
	ID      int64    `json:"update_id"`
	Message *message `json:"message"`
}

// apiError is an error reply of the Bot API.
type apiError struct {
	Method      string
	Code        int
	Description string
	RetryAfter  time.Duration
}

func (e *apiError) Error() string {
	return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Code, e.Description)
}

// permanent errors do not go away by trying again.
func permanent(err error) bool {
	var e *apiError
	return errors.As(err, &e) && e.Code >= 400 && e.Code < 500 &&
		e.Code != http.StatusTooManyRequests && e.Code != http.StatusConflict
}

const maxReply = 16 << 20

// callOnce performs one request. The token is part of the URL, so no error of
// net/http leaves this function unredacted.
func (b *Bot) callOnce(ctx context.Context, method string, params, result any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("telegram %s: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/bot"+b.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram %s: invalid base URL or token", method) // err quotes the URL
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.http.Do(req)
	if err != nil {
		return b.redact(method, err)
	}
	defer resp.Body.Close()

	var reply struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReply)).Decode(&reply); err != nil {
		if resp.StatusCode != http.StatusOK { // for example an HTML page of a proxy
			return &apiError{Method: method, Code: resp.StatusCode, Description: http.StatusText(resp.StatusCode)}
		}
		return b.redact(method, err)
	}
	if !reply.OK {
		code := reply.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &apiError{Method: method, Code: code, Description: b.hide(reply.Description),
			RetryAfter: time.Duration(reply.Parameters.RetryAfter) * time.Second}
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(reply.Result, result); err != nil {
		return b.redact(method, err)
	}
	return nil
}

func (b *Bot) hide(s string) string {
	if b.token == "" {
		return s
	}
	return strings.NewReplacer(b.token, "[token]", url.PathEscape(b.token), "[token]").Replace(s)
}

// redact drops the URL and flattens the error to text. Only the context errors
// stay recognisable.
func (b *Bot) redact(method string, err error) error {
	for _, target := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, target) {
			return fmt.Errorf("telegram %s: %w", method, target)
		}
	}
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return fmt.Errorf("telegram %s: %s", method, b.hide(err.Error()))
}

// call retries temporary failures, waiting as long as Telegram asks.
func (b *Bot) call(ctx context.Context, method string, params, result any) error {
	for attempt := 0; ; attempt++ {
		err := b.callOnce(ctx, method, params, result)
		if err == nil || permanent(err) || attempt == maxRetries || ctx.Err() != nil {
			return err
		}
		if !b.wait(ctx, attempt, err) {
			return err
		}
	}
}

// wait sleeps before the next attempt. It returns false when ctx ends first.
func (b *Bot) wait(ctx context.Context, attempt int, err error) bool {
	d := b.backoff << min(attempt, 6)
	d = min(d, maxBackoff)
	d += rand.N(d/4 + 1)
	var e *apiError
	if errors.As(err, &e) && e.RetryAfter > 0 {
		d = e.RetryAfter
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < d {
		return false
	}
	return sleep(ctx, d)
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
