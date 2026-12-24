package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fardannozami/jangkar/internal/answer"
	"github.com/fardannozami/jangkar/internal/domain"
)

type fakeAsker func(ctx context.Context, q string) (answer.Response, error)

func (f fakeAsker) Ask(ctx context.Context, q string) (answer.Response, error) { return f(ctx, q) }

type fakeCatalog struct{ err error }

func (f fakeCatalog) Ping(context.Context) error { return f.err }
func (f fakeCatalog) Regulations(context.Context) ([]domain.RegulationInfo, error) {
	return []domain.RegulationInfo{{
		Regulation: domain.Regulation{ID: domain.RegulationID{Jenis: "KM", Nomor: "65", Tahun: 2009}, Status: "unknown"},
		AmendedBy:  []domain.Relation{{Regulation: "PM 1 Tahun 2020", Tipe: domain.Mengubah}},
	}}, f.err
}

func handler(ask fakeAsker, cat fakeCatalog, opts Options) http.Handler {
	if opts.AskTimeout == 0 {
		opts.AskTimeout = time.Second
	}
	opts.MaxConcurrent = max(1, opts.MaxConcurrent)
	if opts.RatePerMinute == 0 {
		opts.RatePerMinute = 100
	}
	return NewHandler(ask, cat, http.NotFoundHandler(), opts)
}

func post(h http.Handler, contentType, body string) *httptest.ResponseRecorder {
	return postFrom(h, "192.0.2.1:1", contentType, body)
}

func postFrom(h http.Handler, addr, contentType, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/ask", strings.NewReader(body))
	r.RemoteAddr = addr
	r.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAskStatus(t *testing.T) {
	const js, q = "application/json", `{"question":"apa?"}`
	fail := func(err error) fakeAsker {
		return func(context.Context, string) (answer.Response, error) { return answer.Response{}, err }
	}
	tests := []struct {
		name, contentType, body string
		ask                     fakeAsker
		status                  int
		code                    string
	}{
		{"ok", js + "; charset=utf-8", q, fail(nil), 200, ""},
		{"form post", "text/plain", q, fail(nil), 415, "unsupported_media_type"},
		{"broken json", js, `{`, fail(nil), 400, "invalid_request"},
		{"too large", js, `{"question":"` + strings.Repeat("a", maxBody) + `"}`, fail(nil), 413, "payload_too_large"},
		{"invalid question", js, q, fail(answer.ErrInvalidQuestion), 400, "invalid_request"},
		{"timeout", js, q, func(ctx context.Context, _ string) (answer.Response, error) {
			<-ctx.Done()
			return answer.Response{}, ctx.Err()
		}, 504, "timeout"},
		{"model down", js, q, fail(errors.New("secret host 10.0.0.1")), 503, "unavailable"},
		{"panic", js, q, func(context.Context, string) (answer.Response, error) { panic("x") }, 500, "internal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := post(handler(tt.ask, fakeCatalog{}, Options{AskTimeout: 20 * time.Millisecond}), tt.contentType, tt.body)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.code) {
				t.Errorf("got %d %s, want %d %s", w.Code, w.Body, tt.status, tt.code)
			}
			if strings.Contains(w.Body.String(), "secret") {
				t.Error("internal error leaked")
			}
			if w.Header().Get("Content-Security-Policy") == "" {
				t.Error("no CSP")
			}
		})
	}
}

func TestBusy(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	h := handler(func(context.Context, string) (answer.Response, error) {
		started <- struct{}{}
		<-release
		return answer.Response{}, nil
	}, fakeCatalog{}, Options{})
	done := make(chan struct{})
	go func() { defer close(done); post(h, "application/json", `{}`) }()
	<-started
	if w := post(h, "application/json", `{}`); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("second question of the same client: %d %s", w.Code, w.Body)
	}
	if w := postFrom(h, "198.51.100.7:1", "application/json", `{}`); w.Code != 503 || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "busy") {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	close(release)
	<-done
}

func TestRateLimit(t *testing.T) {
	h := handler(func(context.Context, string) (answer.Response, error) { return answer.Response{}, nil }, fakeCatalog{}, Options{RatePerMinute: 2})
	for i, want := range []int{200, 200, 429} {
		if w := post(h, "application/json", `{}`); w.Code != want {
			t.Errorf("request %d: %d, want %d", i, w.Code, want)
		}
	}
}

func TestLimiterRefills(t *testing.T) {
	now := time.Unix(0, 0)
	l := newLimiter(60, func() time.Time { return now })
	for range 60 {
		l.take("a")
	}
	if wait := l.take("a"); wait != time.Second {
		t.Errorf("wait = %v", wait)
	}
	if l.take("b") != 0 {
		t.Error("clients share a bucket")
	}
	now = now.Add(time.Second)
	if l.take("a") != 0 {
		t.Error("bucket did not refill")
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "[2001:db8::1]:5"
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	if got := clientIP(r, false); got != "2001:db8::/64" {
		t.Errorf("direct: %s", got)
	}
	if got := clientIP(r, true); got != "2.2.2.2" {
		t.Errorf("behind proxy: %s", got)
	}
}

func TestForwardedAddressWithPort(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	for in, want := range map[string]string{"2.2.2.2:5555": "2.2.2.2", "[2001:db8::1]:5": "2001:db8::/64", "x": "unknown"} {
		r.Header.Set("X-Forwarded-For", in)
		if got := clientIP(r, true); got != want {
			t.Errorf("%s = %s, want %s", in, got, want)
		}
	}
}

type countingCatalog struct {
	fakeCatalog
	n *int
}

func (c countingCatalog) Regulations(ctx context.Context) ([]domain.RegulationInfo, error) {
	*c.n++
	return c.fakeCatalog.Regulations(ctx)
}

func TestRegulationsAreCached(t *testing.T) {
	n := 0
	h := NewHandler(nil, countingCatalog{n: &n}, http.NotFoundHandler(), Options{MaxConcurrent: 1, RatePerMinute: 1})
	for range 3 {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/regulations", nil))
	}
	if n != 1 {
		t.Errorf("%d queries, want 1", n)
	}
}

func TestDisconnectWithUnfinishedBodyIsRejected(t *testing.T) {
	asked := false
	srv := httptest.NewServer(handler(func(context.Context, string) (answer.Response, error) {
		asked = true
		return answer.Response{}, nil
	}, fakeCatalog{}, Options{}))
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	const body = `{"question":"apa?"}`
	fmt.Fprintf(conn, "POST /api/ask HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body)+1, body)
	conn.Close()
	srv.Close() // waits for the handler
	if asked {
		t.Error("the model was asked for a client that left")
	}
}

func TestRegulationsAndReady(t *testing.T) {
	get := func(path string, cat fakeCatalog) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler(nil, cat, Options{}).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	var out struct{ Regulations []regulationJSON }
	if err := json.Unmarshal(get("/api/regulations", fakeCatalog{}).Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if r := out.Regulations[0]; r.Regulation != "KM 65 Tahun 2009" || r.Amendments[0].Direction != "by" {
		t.Errorf("got %+v", r)
	}
	for path, want := range map[string]int{"/readyz": 503, "/api/regulations": 503, "/healthz": 200, "/api/x": 404} {
		if w := get(path, fakeCatalog{errors.New("down")}); w.Code != want {
			t.Errorf("%s = %d, want %d", path, w.Code, want)
		}
	}
}
