# Jangkar

**An AI copilot for Indonesian domestic maritime regulations that is anchored to the law.**

Every answer cites the exact `Pasal` and `ayat` it relies on, quotes the text verbatim,
and says "not found" when the regulations do not cover the question. Citations are
checked by deterministic code, not by another model.

Scope: Indonesian shipping law and ministerial regulations on ship safety, load lines,
certification and seaworthiness. All sources are public documents from official sites,
listed with their status evidence in [corpus/README.md](corpus/README.md). IMO conventions
and class rules are out of scope until their licensing is clear.

> Jangkar is a search aid, not legal advice. Always verify against the official text and
> the competent authority.

## Architecture

```
 PDF (peraturan.go.id / JDIH)
        │
  [ingest]  text extraction → parser (Bab / Pasal / Ayat) → embeddings
        │
  [PostgreSQL + pgvector]  regulations · provisions · chunks · amendments
        │
  [query API, Go]
    1. hybrid retrieval: vector + full-text + trigram
    2. rerank (bge-reranker-v2-m3)
    3. LLM answer as JSON with citations
    4. citation verifier: the source was retrieved, the quote is verbatim, and figures and
       articles in the answer come from the sources
       → otherwise retry once with feedback, then withhold the answer
        │
  [web UI] · [JSON API] · [Telegram bot]
```

No Python at runtime: models are served by Ollama (chat, embeddings) and the llama.cpp
server (reranker), and Go talks to them over HTTP. Python is only used to fine-tune the
model in Colab (`training/`).

| Path | What it is |
| --- | --- |
| `corpus` | Regulation texts, their status and the amendment graph (`manifest.json`) |
| `internal/parser` | Regulation text → provisions (`Pasal 12 ayat (3)`) and changed articles |
| `internal/ingest` | Manifest → chunks → embeddings → PostgreSQL |
| `internal/retrieval` | Hybrid search and reranking |
| `internal/answer` | The system prompt, verify-and-retry, refusals |
| `internal/citation` | Deterministic citation verifier |
| `internal/eval`, `eval` | Eval runner and golden set |
| `internal/dataset`, `training` | Dataset generator and fine-tuning on a Colab T4 ([guide](training/COLAB.md)) |
| `internal/infra` | Adapters: PostgreSQL, Ollama, reranker, HTTP API ([docs/api.md](docs/api.md)) |
| `internal/web`, `internal/telegram` | Embedded web UI, Telegram bot |
| `migrations` | PostgreSQL schema, embedded in the binary |
| `compose.public.yml`, `deploy` | Public deployment with HTTPS |

## Getting started

Requirements: Go 1.27+ and Docker. `pdftotext` (poppler-utils) only to ingest PDFs.

```sh
make env       # .env with random database passwords
make up        # postgres + pgvector, ollama, reranker (downloads about 1 GB)
make models    # pull bge-m3 and qwen3:4b (3.7 GB)
make ingest    # create the schema, load and embed the corpus; minutes on CPU
make run       # http://localhost:8080
```

`make` reads `.env`. When you call `go run ./cmd/jangkar` directly with other settings, load it
first: `set -a; . ./.env; set +a`. The command without arguments lists everything it can do:

```sh
make test                                  # unit tests
make test-db                               # also the PostgreSQL tests (needs `make up`)
make eval                                  # golden set through the whole pipeline
go run ./cmd/jangkar eval -retrieval-only  # retrieval only, much faster
go run ./cmd/jangkar ask "Siapa yang menetapkan tingkat keselamatan kapal?"
TELEGRAM_BOT_TOKEN=... go run ./cmd/jangkar telegram
```

### Running it for others

```sh
make env                                                    # then set DOMAIN in .env
alias dc='docker compose -f docker-compose.yml -f compose.public.yml --profile app'
dc up -d --build                                            # HTTPS through Caddy
dc exec ollama ollama pull bge-m3
dc exec ollama ollama pull qwen3:4b
dc run --rm migrate ingest                                  # about 5 minutes on CPU
```

Point the DNS record of `DOMAIN` at the server and open ports 80 and 443; Caddy gets the
certificate. No other port is published. `docker compose --profile app up` without the
second file serves plain HTTP on localhost, and `--profile telegram` starts the bot
(set `TELEGRAM_BOT_TOKEN`).

`migrate` and `ingest` connect as the owner of the database (`DATABASE_URL`). Everything else
uses the role in `APP_DATABASE_URL`, which can read the corpus and write query logs but
cannot change a regulation. PostgreSQL sets the owner's password only when the volume is
created: for an older database, put its password in `.env`, or change it with `ALTER ROLE`.

### Adding a regulation

Add the text or PDF and an entry to `corpus/manifest.json`, then run `make ingest`; unchanged
regulations are skipped. `status` needs the date it was checked on an official page, and
without one the regulation is stored but never cited. `amends` links it to the regulations it
changes. Articles changed in a "Pasal I" are found by the parser; list others in `changes`.

## Retrieval correctness

Four rules keep answers grounded. All of them fail *closed*: when in doubt, the
chunk is not used.

1. **Allowlist, not denylist.** A regulation may be cited only when
   `regulations.citable` is true (`status IN ('berlaku', 'diubah')`).
   `'unknown'` means it has not been checked against JDIH yet, so it is not
   citable. Never filter with `status <> 'dicabut'`: that silently keeps
   `'unknown'` rows, so a regulation that was never checked — and may already be
   revoked — can end up in an answer. Query the `chunks_citable` view instead of
   `chunks` so the filter cannot be forgotten.
2. **Match the operator to the index.** `chunks_embedding_idx` is built with
   `vector_cosine_ops`, so queries must order by `<=>` (cosine distance).
   `<->` (L2) or `<#>` (inner product) do not match the operator class; the index
   is skipped and Postgres falls back to a sequential scan without warning.
3. **Enable `iterative_scan` when filtering.** pgvector applies `WHERE` filters
   *after* the HNSW scan. With `LIMIT 20` plus a status filter, the scan can
   return five rows and raise no error. pgvector 0.8+ continues scanning until
   `LIMIT` is met:

   ```sql
   SET LOCAL hnsw.iterative_scan = relaxed_order;
   SET LOCAL hnsw.max_scan_tuples = 20000;  -- upper bound on work per query
   ```

   `SET LOCAL` scopes both settings to the transaction. `hnsw.ef_search`
   (default 40) is the main speed/recall dial for unfiltered queries.

4. **Outdated wording is not citable.** An article that a later regulation in the corpus
   rewrites or revokes disappears from `chunks_citable`, and the new wording is cited from
   the amending regulation. The graph refers to articles by name, so loading the amended
   regulation again cannot bring old text back.

## Evaluation

`make eval` runs `eval/golden.jsonl`: 32 questions the corpus answers and 10 it does not.
Measured on 25 December 2026 with the stock models:

| | Qwen3 4B (default) | Qwen3 1.7B |
| --- | --- | --- |
| Expected provision among the top 5 retrieved | 30 of 32 | 30 of 32 |
| Questions answered | 31 of 32 | 15 of 32 |
| Answers that cite the expected provision | 29 of 31 | 9 of 15 |
| Citations that point to an expected provision | 52% | 39% |
| Unanswerable questions refused | 10 of 10 | 9 of 10 |
| Median / slowest answer | 31 s / 66 s | 11 s / 28 s |

- The set is small, and the reranker threshold was chosen on the same questions. Expect
  lower numbers on new ones.
- The 1.7B column was measured just before the last verifier check (abbreviations and
  "tanpa ...") was added. Repeated runs can differ by a question or so.
- The score checks which provision is cited, not whether the summary is worded correctly.
- Times are from a laptop with an RTX 3050 (4 GB). On its CPU alone (12 threads) three test
  questions took 93 s (cold start), 40 s and 4 s (refused before the model ran).
- `CHAT_MODEL=qwen3:1.7b` is faster but refuses about half of the questions it could answer.

## Privacy and operation

- Questions and answers are stored in `query_logs` for `QUERY_LOG_DAYS` (90) days. Set
  `QUERY_LOG=false` to store nothing. Questions are never written to the server log.
- There is no authentication. Each client gets `RATE_PER_MINUTE` questions, and at most
  `MAX_CONCURRENT_ASK` run at once. Behind a reverse proxy, set `TRUST_PROXY=true`, or all
  visitors share one limit.
- The server listens on localhost by default. `compose.public.yml` puts Caddy with HTTPS in
  front of it.

## Roadmap

- [x] Pasal / ayat parser, including amending regulations
- [x] Citation verifier
- [x] Ingest, hybrid retrieval, reranking
- [x] Answer endpoint with verify-and-retry
- [x] Eval runner, with retrieval gated in CI
- [x] Amendment graph and status display
- [x] Training dataset generator
- [x] Web UI and Telegram bot
- [ ] Text of the non-convention vessel standard (annex of KM 65 Tahun 2009)
- [x] Fine-tuned model compared against the base model: worse, so not used
      ([result](training/README.md#result))
- [ ] Training data written by people instead of templates

## Known limitations

- **The verifier checks sources, not meaning.** It proves that the quote exists and is current
  law. It cannot prove that the summary reads it correctly or that it answers the question,
  so the UI puts the law itself first.
- The technical standard for non-convention vessels is missing: the official file of KM 65
  Tahun 2009 is a scan without its annex. Questions about the equipment or construction of
  small vessels are refused.
- Annexes and elucidations (Penjelasan) are not parsed, and scanned PDFs need OCR first.
- Some official text layers contain OCR errors ("danlatau"). They are kept as they are.
