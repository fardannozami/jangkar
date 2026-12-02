.PHONY: up down models test run fmt

up:
	docker compose up -d

down:
	docker compose down

# Pull the default local models into the Ollama container.
models:
	docker compose exec ollama ollama pull bge-m3
	docker compose exec ollama ollama pull qwen3:4b-instruct

test:
	go vet ./...
	go test ./...

run:
	go run ./cmd/jangkar serve

fmt:
	gofmt -w .
