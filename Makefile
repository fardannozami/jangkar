.PHONY: env up down models test test-db migrate ingest run eval fmt

# Settings from .env, when it exists.
-include .env
export

# Create .env with random database passwords.
env:
	@test ! -e .env || { echo ".env already exists"; exit 1; }
	@umask 077; random() { od -An -N24 -tx1 /dev/urandom | tr -d ' \n'; }; \
		sed -e "s/CHANGE_ME_OWNER/$$(random)/" -e "s/CHANGE_ME_APP/$$(random)/" .env.example > .env
	@echo "wrote .env"

up:
	docker compose up -d

down:
	docker compose down

# Pull the default local models into the Ollama container.
models:
	docker compose exec ollama ollama pull bge-m3
	docker compose exec ollama ollama pull qwen3:4b

test:
	go vet ./...
	go test ./...

# Also run the PostgreSQL tests, in temporary databases on that server.
test-db:
	@test -n "$(DATABASE_URL)" || { echo "DATABASE_URL is not set, copy .env.example to .env"; exit 1; }
	TEST_DATABASE_URL="$(DATABASE_URL)" go test ./...

migrate:
	go run ./cmd/jangkar migrate

ingest:
	go run ./cmd/jangkar ingest -manifest corpus/manifest.json

run:
	go run ./cmd/jangkar serve

eval:
	go run ./cmd/jangkar eval -golden eval/golden.jsonl

fmt:
	gofmt -w .
