package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fardannozami/jangkar/internal/answer"
	"github.com/fardannozami/jangkar/internal/config"
	"github.com/fardannozami/jangkar/internal/dataset"
	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/eval"
	httpx "github.com/fardannozami/jangkar/internal/infra/http"
	"github.com/fardannozami/jangkar/internal/infra/ollama"
	"github.com/fardannozami/jangkar/internal/infra/postgres"
	"github.com/fardannozami/jangkar/internal/infra/rerank"
	"github.com/fardannozami/jangkar/internal/ingest"
	"github.com/fardannozami/jangkar/internal/llm"
	"github.com/fardannozami/jangkar/internal/parser"
	"github.com/fardannozami/jangkar/internal/retrieval"
	"github.com/fardannozami/jangkar/internal/telegram"
	"github.com/fardannozami/jangkar/internal/web"
)

// app is everything the online commands share.
type app struct {
	cfg       config.Config
	store     *postgres.Store
	ollama    *ollama.Client
	retriever *retrieval.Retriever
	service   *answer.Service
}

// newApp connects as the limited role when there is one.
func newApp(ctx context.Context) (*app, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if cfg.AppDatabaseURL != "" {
		return connect(ctx, cfg, cfg.AppDatabaseURL)
	}
	return connect(ctx, cfg, cfg.DatabaseURL)
}

// newOwnerApp connects as the owner of the schema and brings both the schema and
// the rights of the limited role up to date.
func newOwnerApp(ctx context.Context) (*app, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	a, err := connect(ctx, cfg, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	applied, err := a.store.Migrate(ctx)
	if err == nil && cfg.AppDatabaseURL != "" {
		err = a.store.GrantApp(ctx, cfg.AppDatabaseURL)
	}
	if err != nil {
		a.store.Close()
		return nil, err
	}
	slog.Info("schema is up to date", "applied", applied, "app_role", cfg.AppDatabaseURL != "")
	return a, nil
}

func connect(ctx context.Context, cfg config.Config, databaseURL string) (*app, error) {
	store, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	a := &app{cfg: cfg, store: store, ollama: ollama.New(cfg.OllamaURL, cfg.ChatModel, cfg.EmbedModel)}
	var reranker llm.Reranker
	if cfg.RerankURL != "" {
		reranker = rerank.New(cfg.RerankURL)
	}
	a.retriever = retrieval.New(store, a.ollama, reranker, retrieval.Options{
		Candidates: cfg.RetrieveCandidates, TopK: cfg.RetrieveTopK, MinScore: cfg.RerankMinScore,
	})
	var record func(context.Context, answer.Trace)
	if cfg.QueryLog {
		record = a.record
	}
	a.service = answer.NewService(a.retriever, a.ollama, cfg.ChatModel, record)
	return a, nil
}

// record stores the answer for quality review. A failed log never fails the answer.
func (a *app) record(ctx context.Context, t answer.Trace) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	l := postgres.QueryLog{
		Question: t.Question, Answer: t.Response, Model: t.Response.Model,
		Latency: time.Duration(t.Response.LatencyMS) * time.Millisecond,
	}
	for _, c := range t.Retrieved {
		l.RetrievedIDs = append(l.RetrievedIDs, c.ID)
	}
	if t.Response.RefusalReason != answer.ReasonNotFound {
		valid := !t.Response.Refused
		l.CitationsValid = &valid
	}
	if err := a.store.LogQuery(ctx, l); err != nil {
		slog.Warn("query log", "err", err)
	}
}

// purgeLogs applies the retention period now and then daily. It also runs when
// logging is off, so that older rows still expire.
func (a *app) purgeLogs(ctx context.Context) {
	tick := time.NewTicker(24 * time.Hour)
	defer tick.Stop()
	for {
		n, err := a.store.PurgeQueryLogs(ctx, time.Duration(a.cfg.QueryLogDays)*24*time.Hour)
		if err != nil && ctx.Err() == nil {
			slog.Warn("purge query logs", "err", err)
		} else if n > 0 {
			slog.Info("purged query logs", "rows", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func runParse(_ context.Context, args []string) error {
	fs := flag.NewFlagSet("parse", flag.ContinueOnError)
	reg := fs.String("reg", "", `regulation name, e.g. "KM 65 Tahun 2009"`)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *reg == "" {
		return errUsage
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	id, err := domain.ParseRegulationID(*reg)
	if err != nil {
		return err
	}
	provisions, err := parser.Parse(f, id.String())
	if err != nil {
		return err
	}
	if len(provisions) == 0 {
		return errors.New("no provisions found: the input must be text, and scanned PDFs need OCR first")
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	for _, p := range provisions {
		if err := enc.Encode(p); err != nil {
			return err
		}
	}
	return nil
}

func runMigrate(ctx context.Context, _ []string) error {
	a, err := newOwnerApp(ctx)
	if err != nil {
		return err
	}
	a.store.Close()
	return nil
}

func runIngest(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	manifest := fs.String("manifest", "corpus/manifest.json", "list of regulations to load")
	if err := fs.Parse(args); err != nil {
		return err
	}
	docs, err := ingest.LoadManifest(ctx, *manifest)
	if err != nil {
		return err
	}
	a, err := newOwnerApp(ctx)
	if err != nil {
		return err
	}
	defer a.store.Close()
	return ingest.New(a.store, a.ollama, a.cfg.EmbedModel).Run(ctx, docs)
}

func runServe(ctx context.Context, _ []string) error {
	a, err := newApp(ctx)
	if err != nil {
		return err
	}
	defer a.store.Close()
	go a.purgeLogs(ctx)

	srv := &http.Server{
		Addr: a.cfg.HTTPAddr,
		Handler: httpx.NewHandler(a.service, a.store, web.Handler(), httpx.Options{
			AskTimeout: a.cfg.AskTimeout, MaxConcurrent: a.cfg.MaxConcurrentAsk,
			RatePerMinute: a.cfg.RatePerMinute, TrustProxy: a.cfg.TrustProxy,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      a.cfg.AskTimeout + 15*time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	errc := make(chan error, 1)
	ln, err := net.Listen("tcp", a.cfg.HTTPAddr)
	if err != nil {
		return err
	}
	go func() { errc <- srv.Serve(ln) }()
	slog.Info("jangkar listening", "addr", ln.Addr().String())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		return srv.Close() // answers still running are cut off
	}
	return nil
}

func runAsk(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	a, err := newApp(ctx)
	if err != nil {
		return err
	}
	defer a.store.Close()
	resp, err := a.service.Ask(ctx, strings.Join(args, " "))
	if err != nil {
		return err
	}
	return writeIndented(os.Stdout, resp)
}

func runEval(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	golden := fs.String("golden", "eval/golden.jsonl", "golden set")
	out := fs.String("out", "", "write the full report as JSON to this file")
	retrievalOnly := fs.Bool("retrieval-only", false, "skip the chat model")
	minRecall := fs.Float64("min-recall", 0, "fail below this recall@k")
	minCitation := fs.Float64("min-citation", 0, "fail below this citation accuracy")
	minRefusal := fs.Float64("min-refusal", 0, "fail below this refusal accuracy")
	minAnswer := fs.Float64("min-answer", 0, "fail below this answer rate")
	if err := fs.Parse(args); err != nil {
		return err
	}
	f, err := os.Open(*golden)
	if err != nil {
		return err
	}
	defer f.Close()
	cases, err := eval.LoadCases(f)
	if err != nil {
		return fmt.Errorf("%s: %w", *golden, err)
	}
	a, err := newApp(ctx)
	if err != nil {
		return err
	}
	defer a.store.Close()

	var tracer eval.Tracer
	if !*retrievalOnly {
		tracer = a.service
	}
	rep, err := eval.Run(ctx, cases, a.retriever, tracer, func(o eval.Outcome) {
		slog.Info("case", "id", o.Case.ID, "must_refuse", o.Case.MustRefuse, "hit", o.Hit, "top_score", o.TopScore,
			"refused", o.Refused, "reason", o.Reason, "cited_hit", o.CitedHit, "ms", o.LatencyMS, "text", o.Text, "cited", o.Cited, "err", o.Err)
	})
	if err != nil {
		return err
	}
	if *out != "" {
		of, err := os.Create(*out)
		if err != nil {
			return err
		}
		if err := errors.Join(writeIndented(of, rep), of.Close()); err != nil {
			return err
		}
	}
	summary := rep
	summary.Outcomes = nil
	if err := writeIndented(os.Stdout, summary); err != nil {
		return err
	}

	var failures []error
	gate := func(name string, got, want float64) {
		if got < want {
			failures = append(failures, fmt.Errorf("%s %.3f is below %.3f", name, got, want))
		}
	}
	gate("recall@k", rep.RecallAtK, *minRecall)
	gate("refusal accuracy", rep.RefusalAccuracy, *minRefusal)
	if !*retrievalOnly {
		gate("citation accuracy", rep.CitationAccuracy, *minCitation)
		gate("answer rate", rep.AnswerRate, *minAnswer)
	}
	if rep.Errors > 0 {
		failures = append(failures, fmt.Errorf("%d cases failed with an error", rep.Errors))
	}
	return errors.Join(failures...)
}

func runDataset(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("dataset", flag.ContinueOnError)
	manifest := fs.String("manifest", "corpus/manifest.json", "regulations to build examples from")
	golden := fs.String("golden", "eval/golden.jsonl", "golden set whose questions must not appear")
	val := fs.String("val", "", "comma-separated regulations held out for validation")
	out := fs.String("out", "data", "output directory for train.jsonl and val.jsonl")
	seed := fs.Int64("seed", 3407, "random seed")
	distractors := fs.Int("distractors", 4, "maximum distractor provisions per example")
	refusals := fs.Float64("refusals", 0.2, "share of examples that must be refused")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *val == "" {
		return errors.New("-val is required: training and validation are split by regulation")
	}

	f, err := os.Open(*golden)
	if err != nil {
		return err
	}
	defer f.Close()
	cases, err := eval.LoadCases(f)
	if err != nil {
		return err
	}
	opts := dataset.Options{Seed: *seed, MaxDistractors: *distractors, RefusalRatio: *refusals, GoldenSources: map[string]bool{}}
	for _, c := range cases {
		opts.GoldenQuestions = append(opts.GoldenQuestions, c.Question)
		for _, e := range c.Expected {
			opts.GoldenSources[dataset.SourceKey(e.Regulation, e.Path)] = true
		}
	}
	for _, v := range strings.Split(*val, ",") {
		id, err := domain.ParseRegulationID(strings.TrimSpace(v))
		if err != nil {
			return err
		}
		opts.ValRegulations = append(opts.ValRegulations, id.String())
	}
	docs, err := ingest.LoadManifest(ctx, *manifest)
	if err != nil {
		return err
	}
	var provisions []domain.Provision
	for _, d := range docs {
		provisions = append(provisions, d.Provisions...)
	}
	train, validation, err := dataset.Generate(provisions, opts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	for name, examples := range map[string][]dataset.Example{"train.jsonl": train, "val.jsonl": validation} {
		of, err := os.Create(filepath.Join(*out, name))
		if err != nil {
			return err
		}
		if err := errors.Join(dataset.WriteJSONL(of, examples), of.Close()); err != nil {
			return err
		}
		slog.Info("wrote", "file", of.Name(), "examples", len(examples))
	}
	return nil
}

func runTelegram(ctx context.Context, _ []string) error {
	a, err := newApp(ctx)
	if err != nil {
		return err
	}
	defer a.store.Close()
	if a.cfg.TelegramToken == "" {
		return errors.New("TELEGRAM_BOT_TOKEN is not set")
	}
	go a.purgeLogs(ctx)
	return telegram.New(a.cfg.TelegramToken, a.service,
		telegram.WithAskTimeout(a.cfg.AskTimeout), telegram.WithConcurrency(a.cfg.MaxConcurrentAsk, 16)).Run(ctx)
}

// runHealthcheck lets the container image check itself without a shell.
func runHealthcheck(ctx context.Context, _ []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(cfg.HTTPAddr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort("127.0.0.1", port)+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %s", resp.Status)
	}
	return nil
}

func writeIndented(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
