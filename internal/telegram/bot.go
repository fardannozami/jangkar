// Package telegram answers questions in Telegram chats, using long polling.
package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fardannozami/jangkar/internal/answer"
)

// Asker answers a question; answer.Service implements it.
type Asker interface {
	Ask(ctx context.Context, question string) (answer.Response, error)
}

const (
	defaultBaseURL = "https://api.telegram.org"
	pollTimeout    = 50 * time.Second
	sendTimeout    = 90 * time.Second // includes waiting for flood control
	maxRetries     = 5
	maxBackoff     = 30 * time.Second
	typingEvery    = 4 * time.Second // the indicator lasts 5 seconds
	noticeQueue    = 64
)

type Bot struct {
	token     string
	asker     Asker
	baseURL   string
	http      *http.Client
	log       *slog.Logger
	workers   int
	queue     int
	askLimit  time.Duration
	grace     time.Duration
	backoff   time.Duration
	noticeGap time.Duration

	mu      sync.Mutex
	busy    map[int64]bool      // chats and people with a question queued or being answered
	noticed map[int64]time.Time // last fixed notice per chat
}

type Option func(*Bot)

// WithBaseURL points the bot at another Bot API server.
func WithBaseURL(u string) Option { return func(b *Bot) { b.baseURL = strings.TrimRight(u, "/") } }

// WithHTTPClient sets the client. Its timeout must exceed the 50 second poll.
func WithHTTPClient(c *http.Client) Option { return func(b *Bot) { b.http = c } }

func WithLogger(l *slog.Logger) Option { return func(b *Bot) { b.log = l } }

// WithConcurrency sets how many questions are answered at once and how many
// more may wait. Further questions get a "busy" reply.
func WithConcurrency(workers, queue int) Option {
	return func(b *Bot) { b.workers, b.queue = max(workers, 1), max(queue, 0) }
}

// WithAskTimeout bounds the time for one answer.
func WithAskTimeout(d time.Duration) Option { return func(b *Bot) { b.askLimit = d } }

// WithShutdownGrace is how long running answers may continue after shutdown.
func WithShutdownGrace(d time.Duration) Option { return func(b *Bot) { b.grace = d } }

func New(token string, asker Asker, opts ...Option) *Bot {
	b := &Bot{
		token: strings.TrimSpace(token), asker: asker, baseURL: defaultBaseURL,
		http: &http.Client{Timeout: pollTimeout + 20*time.Second}, log: slog.Default(),
		workers: 2, queue: 16, askLimit: 3 * time.Minute, grace: 20 * time.Second, backoff: time.Second, noticeGap: 3 * time.Second,
		busy: map[int64]bool{}, noticed: map[int64]time.Time{},
	}
	for _, o := range opts {
		o(b)
	}
	// Following a redirect would send the URL, and so the token, elsewhere.
	c := *b.http
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	b.http = &c
	return b
}

// job is a question, or a fixed notice when question is empty.
type job struct {
	msg      *message
	question string
	notice   string
}

// Run polls until ctx ends, then lets running answers finish within the grace
// period. It returns nil after a normal shutdown.
func (b *Bot) Run(ctx context.Context) error {
	if b.token == "" {
		return errors.New("telegram: token is empty")
	}
	var me user
	for attempt := 0; ; attempt++ {
		err := b.callOnce(ctx, "getMe", struct{}{}, &me)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil
		}
		if permanent(err) {
			return err // the token is wrong
		}
		b.log.Warn("telegram is unreachable, retrying", "err", err)
		if !b.wait(ctx, attempt, err) {
			return nil
		}
	}
	b.log.Info("telegram bot started", "username", me.Username)

	// Handlers outlive ctx by the grace period.
	work, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	questions := make(chan job, b.queue)
	notices := make(chan job, noticeQueue)
	var wg sync.WaitGroup
	for range b.workers {
		wg.Go(func() {
			for j := range questions {
				b.answer(ctx, work, j)
			}
		})
	}
	wg.Go(func() {
		for j := range notices {
			b.notify(work, j)
		}
	})

	offset, err := b.poll(ctx, me, questions, notices)
	close(questions)
	close(notices)

	timer := time.AfterFunc(b.grace, cancel)
	defer timer.Stop()
	if offset > 0 {
		// Confirm what was received, so a restart does not answer it again.
		confirm, done := context.WithTimeout(work, 5*time.Second)
		if cerr := b.callOnce(confirm, "getUpdates", pollParams{Offset: offset, Limit: 1, Allowed: allowed}, nil); cerr != nil {
			b.log.Warn("could not confirm the last updates", "err", cerr)
		}
		done()
	}
	wg.Wait()
	b.log.Info("telegram bot stopped")
	return err
}

type pollParams struct {
	Offset  int64    `json:"offset,omitempty"`
	Limit   int      `json:"limit,omitempty"`
	Timeout int      `json:"timeout"`
	Allowed []string `json:"allowed_updates"`
}

var allowed = []string{"message"}

// poll fetches updates and hands them out. It never waits for a handler.
func (b *Bot) poll(ctx context.Context, me user, questions, notices chan<- job) (offset int64, err error) {
	failures := 0
	for ctx.Err() == nil {
		var updates []update
		err := b.callOnce(ctx, "getUpdates", pollParams{Offset: offset, Timeout: int(pollTimeout.Seconds()), Allowed: allowed}, &updates)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			var e *apiError
			if errors.As(err, &e) && (e.Code == http.StatusUnauthorized || e.Code == http.StatusNotFound) {
				return offset, err // the token was revoked
			}
			// 409 means a webhook or a second instance; it can end by itself.
			b.log.Warn("telegram polling failed, retrying", "err", err)
			b.wait(ctx, failures, err)
			failures++
			continue
		}
		failures = 0
		for _, u := range updates {
			offset = max(offset, u.ID+1)
			if u.Message != nil {
				b.dispatch(me, u.Message, questions, notices)
			}
		}
	}
	return offset, nil
}

func (b *Bot) dispatch(me user, m *message, questions, notices chan<- job) {
	question, notice := route(me.Username, m)
	if question != "" {
		switch {
		case !b.acquire(m):
			notice = msgStillWorking
		default:
			select {
			case questions <- job{msg: m, question: question}:
				return
			default:
				b.release(m)
				notice = msgBusy
			}
		}
	}
	if notice == "" || !b.mayNotify(m.Chat.ID) {
		return
	}
	select {
	case notices <- job{msg: m, notice: notice}:
	default:
		b.log.Warn("dropped a notice, the queue is full")
	}
}

// holders are the ids that may have only one question at a time: the chat, and
// the person, who could otherwise use many groups at once. User ids are positive
// and group ids negative, so they share one map.
func holders(m *message) []int64 {
	ids := []int64{m.Chat.ID}
	if m.From != nil && m.From.ID != m.Chat.ID {
		ids = append(ids, m.From.ID)
	}
	return ids
}

func (b *Bot) acquire(m *message) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range holders(m) {
		if b.busy[id] {
			return false
		}
	}
	for _, id := range holders(m) {
		b.busy[id] = true
	}
	return true
}

func (b *Bot) release(m *message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range holders(m) {
		delete(b.busy, id)
	}
}

// mayNotify limits fixed notices to one per chat every few seconds.
func (b *Bot) mayNotify(chatID int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if now.Sub(b.noticed[chatID]) < b.noticeGap {
		return false
	}
	if len(b.noticed) > 1000 {
		maps.DeleteFunc(b.noticed, func(_ int64, at time.Time) bool { return now.Sub(at) >= b.noticeGap })
	}
	b.noticed[chatID] = now
	return true
}

// answer handles one question. running ends at shutdown, work after the grace
// period.
func (b *Bot) answer(running, work context.Context, j job) {
	defer b.release(j.msg)
	if running.Err() != nil { // still queued at shutdown
		b.reply(work, j.msg, []span{{text: msgRestarting}})
		return
	}
	resp, err := b.ask(work, j)
	switch {
	case err == nil:
		b.reply(work, j.msg, render(resp))
		return
	case work.Err() != nil:
		// The grace period is over; still tell the user.
		last, cancel := context.WithTimeout(context.WithoutCancel(work), 3*time.Second)
		defer cancel()
		b.reply(last, j.msg, []span{{text: msgRestarting}})
		return
	}
	b.log.Error("telegram question failed", "err", b.hide(err.Error()))
	text := msgFailed
	if errors.Is(err, context.DeadlineExceeded) {
		text = msgTimeout
	}
	b.reply(work, j.msg, []span{{text: text}})
}

// ask shows the typing indicator while the answer is being prepared.
func (b *Bot) ask(ctx context.Context, j job) (resp answer.Response, err error) {
	ctx, cancel := context.WithTimeout(ctx, b.askLimit)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() {
		for {
			// Only cosmetic, so failures are ignored.
			_ = b.callOnce(ctx, "sendChatAction", map[string]any{"chat_id": j.msg.Chat.ID, "action": "typing"}, nil)
			if !sleep(ctx, typingEvery) {
				return
			}
		}
	})
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return b.asker.Ask(ctx, j.question)
}

type replyParams struct {
	MessageID int64 `json:"message_id"`
	Optional  bool  `json:"allow_sending_without_reply"`
}

type sendParams struct {
	ChatID      int64          `json:"chat_id"`
	ThreadID    int64          `json:"message_thread_id,omitempty"`
	Text        string         `json:"text"`
	ParseMode   string         `json:"parse_mode"`
	LinkPreview map[string]any `json:"link_preview_options"`
	Reply       *replyParams   `json:"reply_parameters,omitempty"`
}

// notify sends a fixed notice once. Waiting for flood control here would let one
// flooded chat hold up the notices of everybody else.
func (b *Bot) notify(ctx context.Context, j job) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b.send(ctx, b.callOnce, j.msg, []span{{text: j.notice}})
}

func (b *Bot) reply(ctx context.Context, m *message, content []span) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	b.send(ctx, b.call, m, content)
}

func (b *Bot) send(ctx context.Context, call func(context.Context, string, any, any) error, m *message, content []span) {
	for i, part := range split(content, maxMessage) {
		p := sendParams{ChatID: m.Chat.ID, Text: toHTML(part), ParseMode: "HTML", LinkPreview: map[string]any{"is_disabled": true}}
		if m.IsTopic {
			p.ThreadID = m.ThreadID
		}
		if i == 0 {
			p.Reply = &replyParams{MessageID: m.ID, Optional: true}
		}
		if err := call(ctx, "sendMessage", p, nil); err != nil {
			b.log.Warn("could not send a telegram message", "err", err) // e.g. blocked by the user
			return
		}
	}
}

// route decides what a message asks for: a question, a fixed notice or, when
// both are empty, nothing. In groups only commands and mentions count.
func route(username string, m *message) (question, notice string) {
	if m.From != nil && m.From.IsBot {
		return "", ""
	}
	private := m.Chat.Type == "private"
	if !private && m.Chat.Type != "group" && m.Chat.Type != "supergroup" {
		return "", ""
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		if private {
			return "", msgTextOnly
		}
		return "", ""
	}

	if strings.HasPrefix(text, "/") {
		cmd, args := text, ""
		if i := strings.IndexFunc(text, func(r rune) bool { return r == ' ' || r == '\n' || r == '\t' }); i > 0 {
			cmd, args = text[:i], text[i:]
		}
		name, target, addressed := strings.Cut(cmd[1:], "@")
		if addressed && !strings.EqualFold(target, username) {
			return "", "" // for another bot
		}
		switch strings.ToLower(name) {
		case "start":
			return "", msgStart
		case "help", "bantuan":
			return "", msgHelp
		case "tanya":
			if strings.TrimSpace(args) == "" {
				return "", msgUsage
			}
			return checkLength(args)
		}
		if private || addressed {
			return "", msgUnknown
		}
		return "", ""
	}
	if private {
		return checkLength(text)
	}

	if username == "" {
		return "", ""
	}
	mention := regexp.MustCompile(`(?i)(^|[^\w@])@` + regexp.QuoteMeta(username) + `\b`)
	if !mention.MatchString(text) {
		return "", ""
	}
	if text = strings.TrimSpace(mention.ReplaceAllString(text, "$1")); text == "" {
		return "", msgUsage
	}
	return checkLength(text)
}

func checkLength(s string) (question, notice string) {
	s = strings.Join(strings.Fields(s), " ")
	switch n := utf8.RuneCountInString(s); {
	case n < answer.MinQuestion:
		return "", msgTooShort
	case n > answer.MaxQuestion:
		return "", msgTooLong
	}
	return s, ""
}
