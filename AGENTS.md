# Jangkar Agent Guidelines

Reference for AI agents working on this repo. Read `README.md` first.

## Rules

- **Go only at runtime.** Python lives in `training/` and is never imported by the service.
- **Citations are verified by code.** Never replace `internal/citation` with an LLM judge,
  and never return an answer whose citations fail verification.
- **Decode deterministically** (temperature 0) for anything user-facing.
- **One system prompt.** The prompt used by the Go service and the one in the training
  data must be identical; change both together.
- **Eval hygiene.** Questions in `eval/golden.jsonl` must never appear in training data.
  Split training and eval data by regulation.
- The embedding dimension in `migrations/` (1024) is tied to the embedding model.
  Changing the model means a new migration and re-embedding every chunk.
- No secrets in code, notebooks or notebook outputs. Notebooks read `HF_TOKEN` from
  Colab Secrets.

## Layout

- `cmd/jangkar`: CLI entry point (`parse`, `serve`)
- `internal/domain`: core types (`Provision`)
- `internal/parser`, `internal/citation`: pure logic, fully unit tested
- `internal/llm`: interfaces; `internal/infra/*`: adapters (Ollama, HTTP, Postgres)

Run `make test` before finishing any change.
