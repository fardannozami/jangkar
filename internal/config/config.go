package config

import "os"

type Config struct {
	HTTPAddr    string
	DatabaseURL string
	OllamaURL   string
	ChatModel   string
	EmbedModel  string
	RerankURL   string
}

func Load() Config {
	return Config{
		HTTPAddr:    env("HTTP_ADDR", ":8080"),
		DatabaseURL: env("DATABASE_URL", "postgres://jangkar:jangkar@localhost:5432/jangkar?sslmode=disable"),
		OllamaURL:   env("OLLAMA_URL", "http://localhost:11434"),
		ChatModel:   env("CHAT_MODEL", "qwen3:4b-instruct"),
		EmbedModel:  env("EMBED_MODEL", "bge-m3"),
		RerankURL:   env("RERANK_URL", "http://localhost:8081"),
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
