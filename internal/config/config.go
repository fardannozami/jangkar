package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTPAddr    string
	DatabaseURL string // owner of the schema: migrate and ingest
	// AppDatabaseURL is the limited role for everything else; empty means DatabaseURL.
	AppDatabaseURL string
	OllamaURL      string
	ChatModel      string
	EmbedModel     string
	RerankURL      string // empty disables reranking

	RetrieveCandidates int
	RetrieveTopK       int
	RerankMinScore     float64

	AskTimeout       time.Duration
	MaxConcurrentAsk int
	RatePerMinute    int
	TrustProxy       bool // take the client address from X-Forwarded-For
	QueryLog         bool
	QueryLogDays     int

	TelegramToken string
}

func Load() (Config, error) {
	var errs []error
	number := func(key string, fallback float64) float64 {
		v := os.Getenv(key)
		if v == "" {
			return fallback
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			errs = append(errs, fmt.Errorf("%s: %q is not a number", key, v))
		}
		return n
	}
	positive := func(key string, fallback int) int {
		f := number(key, float64(fallback))
		if f < 1 || f > math.MaxInt32 || f != math.Trunc(f) {
			errs = append(errs, fmt.Errorf("%s must be a whole number of at least 1", key))
		}
		return int(f)
	}
	boolean := func(key string, fallback bool) bool {
		v := os.Getenv(key)
		if v == "" {
			return fallback
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q is not true or false", key, v))
		}
		return b
	}

	rerank, set := os.LookupEnv("RERANK_URL")
	if !set {
		rerank = "http://localhost:8081"
	}
	cfg := Config{
		HTTPAddr:       env("HTTP_ADDR", "127.0.0.1:8080"),
		DatabaseURL:    env("DATABASE_URL", "postgres://jangkar:jangkar@localhost:5432/jangkar?sslmode=disable"),
		AppDatabaseURL: os.Getenv("APP_DATABASE_URL"),
		OllamaURL:      env("OLLAMA_URL", "http://localhost:11434"),
		ChatModel:      env("CHAT_MODEL", "qwen3:4b"),
		EmbedModel:     env("EMBED_MODEL", "bge-m3"),
		RerankURL:      rerank,

		RetrieveCandidates: positive("RETRIEVE_CANDIDATES", 20),
		RetrieveTopK:       positive("RETRIEVE_TOP_K", 5),
		RerankMinScore:     number("RERANK_MIN_SCORE", -5),

		AskTimeout:       time.Duration(positive("ASK_TIMEOUT_SECONDS", 180)) * time.Second,
		MaxConcurrentAsk: positive("MAX_CONCURRENT_ASK", 2),
		RatePerMinute:    positive("RATE_PER_MINUTE", 10),
		TrustProxy:       boolean("TRUST_PROXY", false),
		QueryLog:         boolean("QUERY_LOG", true),
		QueryLogDays:     positive("QUERY_LOG_DAYS", 90),

		TelegramToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
	}
	return cfg, errors.Join(errs...)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
