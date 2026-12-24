// Package http serves the JSON API (docs/api.md) and the web UI.
package http

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/fardannozami/jangkar/internal/answer"
	"github.com/fardannozami/jangkar/internal/domain"
)

type Asker interface {
	Ask(ctx context.Context, question string) (answer.Response, error)
}

type Catalog interface {
	Regulations(ctx context.Context) ([]domain.RegulationInfo, error)
	Ping(ctx context.Context) error
}

type Options struct {
	AskTimeout    time.Duration
	MaxConcurrent int
	RatePerMinute int
	TrustProxy    bool
}

type server struct {
	asker   Asker
	catalog Catalog
	opts    Options
	slots   chan struct{}
	limiter *limiter
}

const maxBody = 8 << 10

func NewHandler(asker Asker, catalog Catalog, ui http.Handler, opts Options) http.Handler {
	s := &server{
		asker: asker, catalog: catalog, opts: opts,
		slots:   make(chan struct{}, opts.MaxConcurrent),
		limiter: newLimiter(opts.RatePerMinute, time.Now),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("POST /api/ask", s.ask)
	mux.HandleFunc("GET /api/regulations", s.regulations)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "invalid_request", "Alamat API tidak ditemukan.")
	})
	mux.Handle("/", ui)
	return secure(recoverPanic(mux))
}

func (s *server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.catalog.Ping(ctx); err != nil {
		slog.WarnContext(ctx, "not ready", "err", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Basis data belum siap.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) ask(w http.ResponseWriter, r *http.Request) {
	// Requiring JSON also makes browsers preflight cross-site requests, which
	// this server never allows, so other sites cannot spend our model time.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Kirim permintaan sebagai application/json.")
		return
	}
	if wait := s.limiter.take(clientIP(r, s.opts.TrustProxy)); wait > 0 {
		retryAfter(w, wait)
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Terlalu banyak pertanyaan. Coba lagi sebentar lagi.")
		return
	}

	var req struct {
		Question string `json:"question"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "Pertanyaan terlalu panjang.")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "Isi permintaan bukan JSON yang valid.")
		return
	}

	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		retryAfter(w, 15*time.Second)
		writeError(w, http.StatusServiceUnavailable, "busy", "Jangkar sedang memproses pertanyaan lain. Coba lagi sebentar lagi.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.opts.AskTimeout)
	defer cancel()
	start := time.Now()
	resp, err := s.asker.Ask(ctx, req.Question)
	// The question itself stays out of the server log: it can be sensitive.
	log := slog.With("duration", time.Since(start).Round(time.Millisecond))
	switch {
	case err == nil:
		log.Info("ask", "refused", resp.Refused, "reason", resp.RefusalReason, "citations", len(resp.Citations))
		writeJSON(w, http.StatusOK, resp)
	case errors.Is(err, answer.ErrInvalidQuestion):
		writeError(w, http.StatusBadRequest, "invalid_request", "Pertanyaan harus 3 sampai 500 karakter.")
	case r.Context().Err() != nil:
		log.Info("ask cancelled by client")
	case errors.Is(err, context.DeadlineExceeded):
		log.Warn("ask timed out")
		writeError(w, http.StatusGatewayTimeout, "timeout", "Model terlalu lama menjawab. Coba pertanyaan yang lebih singkat.")
	default:
		log.Error("ask failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Layanan model atau basis data sedang tidak tersedia.")
	}
}

type amendmentJSON struct {
	Direction  string `json:"direction"`
	Regulation string `json:"regulation"`
	Tipe       string `json:"tipe"`
}

type regulationJSON struct {
	Regulation      string          `json:"regulation"`
	Judul           string          `json:"judul"`
	Status          string          `json:"status"`
	StatusCheckedAt *string         `json:"status_checked_at"`
	Citable         bool            `json:"citable"`
	URLSumber       string          `json:"url_sumber"`
	Provisions      int             `json:"provisions"`
	Amendments      []amendmentJSON `json:"amendments"`
}

func (s *server) regulations(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	list, err := s.catalog.Regulations(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list regulations", "err", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Basis data sedang tidak tersedia.")
		return
	}
	out := make([]regulationJSON, 0, len(list))
	for _, reg := range list {
		j := regulationJSON{
			Regulation: reg.ID.String(), Judul: reg.Judul, Status: reg.Status, StatusCheckedAt: reg.StatusCheckedAt,
			Citable: reg.Citable, URLSumber: reg.URLSumber, Provisions: reg.Provisions, Amendments: []amendmentJSON{},
		}
		for _, a := range reg.AmendedBy {
			j.Amendments = append(j.Amendments, amendmentJSON{"by", a.Regulation, string(a.Tipe)})
		}
		for _, a := range reg.Amends {
			j.Amendments = append(j.Amendments, amendmentJSON{"to", a.Regulation, string(a.Tipe)})
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{"regulations": out})
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; "+
			"img-src 'self' data:; connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				slog.Error("panic", "value", v, "path", r.URL.Path, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal", "Terjadi kesalahan di server.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func retryAfter(w http.ResponseWriter, d time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int((d+time.Second-1)/time.Second))))
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("write response", "err", err)
	}
}
