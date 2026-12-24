# Jangkar Agent Guidelines

Reference for AI agents working on this repo. Read `README.md` first.

## Rules

- **Go only at runtime.** Python lives in `training/` and is never imported by the service.
- **Citations are verified by code.** Never replace `internal/citation` with an LLM judge,
  and never return an answer whose citations fail verification.
- **Decode deterministically** (temperature 0) for anything user-facing.
- **One system prompt.** The prompt used by the Go service and the one in the training
  data must be identical; change both together.
- **Status is a legal claim.** Never set `berlaku`/`diubah` in the manifest without checking an
  official page. Read chunks only through the `chunks_citable` view.
- **Eval hygiene.** Questions in `eval/golden.jsonl` must never appear in training data.
  Split training and validation data by regulation. Provisions that answer a golden question
  are excluded from training.
- The embedding dimension in `migrations/` (1024) is tied to the embedding model.
  Changing the model means a new migration and re-embedding every chunk.
- No secrets in code, notebooks or notebook outputs. Notebooks read `HF_TOKEN` from
  Colab Secrets.

## Layout

- `cmd/jangkar`: CLI entry point
- `internal/domain`: core types (`Provision`)
- `internal/parser`, `internal/citation`, `internal/dataset`: pure logic, fully unit tested
- `internal/answer`: the system prompt and the verify-and-retry loop
- `internal/llm`: interfaces; `internal/infra/*`: adapters (Ollama, reranker, HTTP, Postgres)
- `corpus/manifest.json`: regulations, status and amendments; evidence in `corpus/README.md`
- `docs/api.md`: contract between the server and the web UI; change both together

Run `make test` before finishing any change, and `make test-db` when it touches SQL.
After changing retrieval, the prompt or the corpus, run `make eval` and update the README.
