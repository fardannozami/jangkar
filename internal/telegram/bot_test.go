package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/fardannozami/jangkar/internal/answer"
)

const testToken = "123456:SECRET-token"

type askFunc func(context.Context, string) (answer.Response, error)

func (f askFunc) Ask(ctx context.Context, q string) (answer.Response, error) { return f(ctx, q) }

// fakeAPI is a Bot API server with queued updates.
type fakeAPI struct {
	*httptest.Server
	t       *testing.T
	mu      sync.Mutex
	pending []update
	offsets []int64
	typing  int
	sent    chan sendParams
	// fail may answer a request itself; it returns true when it did.
	fail func(method string, w http.ResponseWriter) bool
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{t: t, sent: make(chan sendParams, 100)}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	method, ok := strings.CutPrefix(r.URL.Path, "/bot"+testToken+"/")
	if !ok {
		f.t.Errorf("unexpected path %s", r.URL.Path)
	}
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	fail := f.fail
	f.mu.Unlock()
	if fail != nil && fail(method, w) {
		return
	}
	result := any(true)
	switch method {
	case "getMe":
		result = user{ID: 1, IsBot: true, Username: "JangkarBot"}
	case "getUpdates":
		var p pollParams
		if err := json.Unmarshal(body, &p); err != nil {
			f.t.Error(err)
		}
		result = f.updates(r.Context(), p)
	case "sendChatAction":
		f.mu.Lock()
		f.typing++
		f.mu.Unlock()
	case "sendMessage":
		var p sendParams
		if err := json.Unmarshal(body, &p); err != nil {
			f.t.Error(err)
		}
		f.sent <- p
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *fakeAPI) updates(ctx context.Context, p pollParams) []update {
	f.mu.Lock()
	f.offsets = append(f.offsets, p.Offset)
	f.mu.Unlock()
	for {
		f.mu.Lock()
		out := []update{}
		for _, u := range f.pending {
			if u.ID >= p.Offset {
				out = append(out, u)
			}
		}
		f.pending = out
		f.mu.Unlock()
		if len(out) > 0 || p.Timeout == 0 || !sleep(ctx, 5*time.Millisecond) {
			return out
		}
	}
}

func (f *fakeAPI) push(id int64, m message) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = append(f.pending, update{ID: id, Message: &m})
}

func (f *fakeAPI) next() sendParams {
	f.t.Helper()
	select {
	case p := <-f.sent:
		return p
	case <-time.After(5 * time.Second):
		f.t.Fatal("no message was sent")
		return sendParams{}
	}
}

func private(chatID int64, text string) message {
	return message{ID: 10, From: &user{ID: chatID}, Chat: chat{ID: chatID, Type: "private"}, Text: text}
}

// start runs the bot; stop shuts it down and returns the result of Run.
func start(t *testing.T, f *fakeAPI, a Asker, opts ...Option) (stop func() error) {
	t.Helper()
	b := New(testToken, a, append([]Option{WithBaseURL(f.URL), WithLogger(slog.New(slog.DiscardHandler))}, opts...)...)
	b.backoff = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	var once sync.Once
	var err error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case err = <-done:
			case <-time.After(10 * time.Second):
				t.Error("Run did not return")
			}
		})
		return err
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

func good() answer.Response {
	checked := "2026-12-24"
	return answer.Response{Text: "Wajib <5 GT & lebih.", Citations: []answer.CitedProvision{{
		Regulation: "PM 99 Tahun 2099", Path: "Pasal 2 ayat (1)", Quote: "wajib <b>dilengkapi</b> baju penolong",
		Status: "diubah", StatusCheckedAt: &checked, URLSumber: "https://example.test/a?b=1&c=2",
		AmendedBy: []answer.Amendment{{Regulation: "PM 1 Tahun 2100", Tipe: "mengubah"}},
	}}}
}

func TestAnswersQuestion(t *testing.T) {
	f := newFakeAPI(t)
	asked := make(chan string, 1)
	stop := start(t, f, askFunc(func(ctx context.Context, q string) (answer.Response, error) {
		asked <- q
		for sleep(ctx, time.Millisecond) {
			f.mu.Lock()
			seen := f.typing > 0
			f.mu.Unlock()
			if seen {
				break
			}
		}
		return good(), nil
	}))
	f.push(41, private(7, "  Apa   kewajiban\nnakhoda? "))
	p := f.next()
	if q := <-asked; q != "Apa kewajiban nakhoda?" {
		t.Errorf("question = %q", q)
	}
	if p.ChatID != 7 || p.ParseMode != "HTML" || p.Reply == nil || p.Reply.MessageID != 10 {
		t.Errorf("params = %+v", p)
	}
	for _, want := range []string{
		"Wajib &lt;5 GT &amp; lebih.", "<b>PM 99 Tahun 2099, Pasal 2 ayat (1)</b>", "“wajib &lt;b&gt;dilengkapi&lt;/b&gt; baju penolong”",
		"diperiksa 2026-12-24", "telah diubah oleh PM 1 Tahun 2100", `<a href="https://example.test/a?b=1&amp;c=2">`, "bukan nasihat hukum",
	} {
		if !strings.Contains(p.Text, want) {
			t.Errorf("reply lacks %q:\n%s", want, p.Text)
		}
	}
	if err := stop(); err != nil {
		t.Errorf("Run = %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if last := f.offsets[len(f.offsets)-1]; last != 42 {
		t.Errorf("last offset = %d, want 42", last)
	}
	if f.typing == 0 {
		t.Error("no typing indicator")
	}
}

func TestPollingContinuesWhileAnswering(t *testing.T) {
	f := newFakeAPI(t)
	release := make(chan struct{})
	asked := make(chan struct{}, 10)
	start(t, f, askFunc(func(ctx context.Context, _ string) (answer.Response, error) {
		asked <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return good(), ctx.Err()
	}), WithConcurrency(1, 1))

	expect := func(id, chatID int64, text, want string) {
		t.Helper()
		f.push(id, private(chatID, text))
		if p := f.next(); p.ChatID != chatID || !strings.Contains(p.Text, want) {
			t.Errorf("got chat %d %q, want %q", p.ChatID, p.Text, want)
		}
	}
	f.push(1, private(1, "pertanyaan satu"))
	<-asked
	expect(2, 1, "pertanyaan dua", "masih diproses") // same chat
	f.push(3, private(2, "pertanyaan tiga"))         // waits in the queue
	expect(4, 3, "pertanyaan empat", "banyak pertanyaan")
	expect(5, 4, "/help", "Cara memakai")
	f.push(6, private(4, "/help")) // a second notice within seconds is dropped
	close(release)
	got := map[int64]bool{f.next().ChatID: true, f.next().ChatID: true}
	if !got[1] || !got[2] {
		t.Errorf("answered chats: %v", got)
	}
	expect(7, 1, "pertanyaan lagi", "Dasar hukum") // the chat is free again
}

func TestOneQuestionPerPersonAcrossGroups(t *testing.T) {
	b := New("t", nil)
	in := func(chatID, userID int64) *message {
		m := &message{From: &user{ID: userID}}
		m.Chat.ID = chatID
		return m
	}
	if !b.acquire(in(-1, 7)) || b.acquire(in(-2, 7)) || b.acquire(in(-1, 8)) || !b.acquire(in(-2, 8)) {
		t.Error("want one question per chat and per person")
	}
	b.release(in(-1, 7))
	if !b.acquire(in(-3, 7)) {
		t.Error("the person is still blocked after the answer")
	}
}

func TestRetriesHonourRetryAfter(t *testing.T) {
	f := newFakeAPI(t)
	var mu sync.Mutex
	var times []time.Time
	f.fail = func(method string, w http.ResponseWriter) bool {
		if method != "sendMessage" {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		times = append(times, time.Now())
		switch len(times) {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`)
			return true
		case 2:
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, "<html>")
			return true
		}
		return false
	}
	start(t, f, askFunc(func(context.Context, string) (answer.Response, error) { return good(), nil }))
	f.push(1, private(1, "pertanyaan"))
	f.next()
	mu.Lock()
	defer mu.Unlock()
	if len(times) != 3 || times[1].Sub(times[0]) < time.Second {
		t.Errorf("attempts at %v", times)
	}
}

func TestPollingSurvivesErrors(t *testing.T) {
	f := newFakeAPI(t)
	n := 0
	f.fail = func(method string, w http.ResponseWriter) bool {
		if method != "getUpdates" || n >= 3 {
			return false
		}
		n++
		w.WriteHeader([]int{500, 409, 502}[n-1])
		return true
	}
	start(t, f, askFunc(func(context.Context, string) (answer.Response, error) { return good(), nil }))
	f.push(1, private(1, "pertanyaan"))
	f.next()
}

func TestWrongTokenStopsAndIsNotLeaked(t *testing.T) {
	f := newFakeAPI(t)
	f.fail = func(_ string, w http.ResponseWriter) bool {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"ok":false,"error_code":401,"description":"Unauthorized `+testToken+`"}`)
		return true
	}
	err := New(testToken, nil, WithBaseURL(f.URL)).Run(t.Context())
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err = %v", err)
	}
	if err := New(" ", nil).Run(t.Context()); err == nil {
		t.Error("empty token accepted")
	}
}

func TestTokenNeverInErrorsOrLogs(t *testing.T) {
	var logs bytes.Buffer
	redirect := httptest.NewServer(http.RedirectHandler("http://127.0.0.1:1/elsewhere", http.StatusFound))
	defer redirect.Close()
	for _, base := range []string{"http://127.0.0.1:1", "http://bad host", "nope://x", "http://%zz", redirect.URL} {
		b := New(testToken, nil, WithBaseURL(base), WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
		b.backoff = time.Millisecond
		if err := b.callOnce(t.Context(), "getMe", struct{}{}, nil); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: err = %v", base, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		if err := b.Run(ctx); err != nil && strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: Run = %v", base, err)
		}
		cancel()
	}
	if logs.Len() == 0 || strings.Contains(logs.String(), "SECRET") {
		t.Errorf("logs = %s", logs.String())
	}
	b := New(testToken+"\n\x7f", nil)
	b.token = testToken + "\x7f" // makes the URL invalid
	if err := b.callOnce(t.Context(), "getMe", struct{}{}, nil); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err = %v", err)
	}
}

func TestShutdownFinishesRunningAnswer(t *testing.T) {
	f := newFakeAPI(t)
	asked, release := make(chan struct{}), make(chan struct{})
	stop := start(t, f, askFunc(func(ctx context.Context, _ string) (answer.Response, error) {
		close(asked)
		<-release
		return good(), ctx.Err()
	}), WithConcurrency(1, 5))
	f.push(1, private(1, "berjalan"))
	<-asked
	f.push(2, private(2, "menunggu"))
	f.push(3, private(3, "/help"))
	f.next() // proves that update 2 is queued
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if p := f.next(); p.ChatID != 1 || !strings.Contains(p.Text, "Dasar hukum") {
		t.Errorf("running question got %q", p.Text)
	}
	if p := f.next(); p.ChatID != 2 || !strings.Contains(p.Text, "dimulai ulang") {
		t.Errorf("queued question got %q", p.Text)
	}
}

func TestShutdownGraceEnds(t *testing.T) {
	f := newFakeAPI(t)
	asked := make(chan struct{})
	stop := start(t, f, askFunc(func(ctx context.Context, _ string) (answer.Response, error) {
		close(asked)
		<-ctx.Done()
		return answer.Response{}, ctx.Err()
	}), WithShutdownGrace(20*time.Millisecond))
	f.push(1, private(1, "lama sekali"))
	<-asked
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if p := f.next(); !strings.Contains(p.Text, "dimulai ulang") {
		t.Errorf("got %q", p.Text)
	}
}

func TestFailuresAreReported(t *testing.T) {
	for want, ask := range map[string]askFunc{
		"gangguan": func(context.Context, string) (answer.Response, error) {
			return answer.Response{}, errors.New("db down")
		},
		"Terjadi": func(context.Context, string) (answer.Response, error) { panic("boom") },
		"terlalu lama": func(ctx context.Context, _ string) (answer.Response, error) {
			<-ctx.Done()
			return answer.Response{}, ctx.Err()
		},
	} {
		f := newFakeAPI(t)
		start(t, f, ask, WithAskTimeout(20*time.Millisecond))
		f.push(1, private(1, "pertanyaan"))
		if p := f.next(); !strings.Contains(p.Text, want) || strings.Contains(p.Text, "db down") {
			t.Errorf("got %q, want %q", p.Text, want)
		}
	}
}

func TestRoute(t *testing.T) {
	tests := []struct {
		chat, text       string
		question, notice string
	}{
		{"private", "Apa itu kapal?", "Apa itu kapal?", ""},
		{"private", "/start", "", msgStart},
		{"private", "/HELP@jangkarbot", "", msgHelp},
		{"private", "/tanya Apa itu\nkapal?", "Apa itu kapal?", ""},
		{"private", "/tanya", "", msgUsage},
		{"private", "/lain", "", msgUnknown},
		{"private", "", "", msgTextOnly},
		{"private", "ya", "", msgTooShort},
		{"private", strings.Repeat("é", 501), "", msgTooLong},
		{"private", strings.Repeat("é", 500), strings.Repeat("é", 500), ""},
		{"group", "Apa itu kapal?", "", ""},
		{"group", "", "", ""},
		{"group", "/help", "", msgHelp},
		{"group", "/lain", "", ""},
		{"group", "/help@OtherBot", "", ""},
		{"supergroup", "/tanya@JangkarBot Apa itu kapal?", "Apa itu kapal?", ""},
		{"supergroup", "@jangkarbot Apa itu kapal?", "Apa itu kapal?", ""},
		{"group", "Apa itu kapal, @JangkarBot?", "Apa itu kapal, ?", ""},
		{"group", "@JangkarBot", "", msgUsage},
		{"group", "@JangkarBotLain Apa itu kapal?", "", ""},
		{"group", "surat@JangkarBot apa", "", ""},
		{"channel", "/help", "", ""},
	}
	for _, tt := range tests {
		q, n := route("JangkarBot", &message{Chat: chat{Type: tt.chat}, Text: tt.text})
		if q != tt.question || n != tt.notice {
			t.Errorf("route(%s, %.40q) = %q, %q", tt.chat, tt.text, q, n)
		}
	}
	if q, n := route("JangkarBot", &message{From: &user{IsBot: true}, Chat: chat{Type: "private"}, Text: "Apa itu kapal?"}); q+n != "" {
		t.Error("answered another bot")
	}
}

func TestRenderRefusals(t *testing.T) {
	for want, r := range map[string]answer.Response{
		msgNotFound:   {Refused: true, RefusalReason: answer.ReasonNotFound},
		msgUnverified: {Refused: true, RefusalReason: answer.ReasonUnverified},
	} {
		if got := toHTML(render(r)); !strings.Contains(got, want) || !strings.Contains(got, disclaimer) {
			t.Errorf("got %q", got)
		}
	}
	if got := toHTML(render(answer.Response{Text: "Tanpa sumber."})); strings.Contains(got, "Tanpa sumber") {
		t.Errorf("showed an answer without citations: %q", got)
	}
}

func TestRenderStatus(t *testing.T) {
	for _, tt := range []struct {
		c    answer.CitedProvision
		want string
		warn bool
	}{
		{answer.CitedProvision{Status: "berlaku"}, "tidak tercatat", false},
		{answer.CitedProvision{Status: "diubah"}, "telah diubah.", true},
		{answer.CitedProvision{Status: "unknown"}, "belum dipastikan", true},
		{answer.CitedProvision{Status: "berlaku", AmendedBy: []answer.Amendment{{Regulation: "X", Tipe: "mencabut"}}}, "oleh X", true},
	} {
		tt.c.URLSumber = "javascript:alert(1)"
		got := toHTML(render(answer.Response{Text: "a", Citations: []answer.CitedProvision{tt.c}}))
		if !strings.Contains(got, tt.want) || strings.Contains(got, "⚠️") != tt.warn || strings.Contains(got, "javascript") {
			t.Errorf("%+v: %s", tt.c, got)
		}
	}
}

func TestSplit(t *testing.T) {
	inputs := map[string][]span{
		"emoji without breaks": {{text: strings.Repeat("⚓😀", 5000), tag: "b"}},
		"words":                {{text: strings.Repeat("kapal & laut ", 1500)}, {text: strings.Repeat("miring ", 900), tag: "i"}},
		"lines":                {{text: strings.Repeat(strings.Repeat("x", 99)+"\n", 100)}},
		"blank tail":           {{text: strings.Repeat("a", 4096) + strings.Repeat("\n", 50)}},
	}
	for name, in := range inputs {
		var want, got strings.Builder
		for _, s := range in {
			want.WriteString(s.text)
		}
		for _, part := range split(in, maxMessage) {
			var text strings.Builder
			for _, s := range part {
				text.WriteString(s.text)
			}
			if n := len(utf16.Encode([]rune(text.String()))); n > maxMessage || n == 0 {
				t.Errorf("%s: part has %d units", name, n)
			}
			if name == "lines" && !strings.HasSuffix(text.String(), "\n") {
				t.Errorf("%s: cut inside a line", name)
			}
			got.WriteString(text.String())
		}
		if strings.TrimSpace(got.String()) != strings.TrimSpace(want.String()) {
			t.Errorf("%s: text changed", name)
		}
	}
	if got := split([]span{{text: " \n"}}, 10); len(got) != 0 {
		t.Errorf("blank content gives %v", got)
	}
}

func TestLongAnswerIsSentInOrder(t *testing.T) {
	f := newFakeAPI(t)
	r := good()
	r.Text = strings.Repeat("Kalimat panjang < 5. ", 600)
	start(t, f, askFunc(func(context.Context, string) (answer.Response, error) { return r, nil }))
	m := private(1, "pertanyaan")
	m.ThreadID, m.IsTopic = 9, true
	f.push(1, m)
	first := f.next()
	var last sendParams
	for !strings.Contains(last.Text, "bukan nasihat hukum") {
		last = f.next()
	}
	if first.Reply == nil || last.Reply != nil || last.ThreadID != 9 || length(first.Text) < 3000 {
		t.Errorf("first %+v, last %+v", first.Reply, last)
	}
}
