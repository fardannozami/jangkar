# Jangkar

**An AI copilot for Indonesian domestic maritime regulations that is anchored to the law.**

Every answer cites the exact `Pasal` and `ayat` it relies on, quotes the text verbatim,
and says "not found" when the regulations do not cover the question. Citations are
checked by deterministic code, not by another model.

Scope of the first version: Indonesian non-convention vessel standards (Standar Kapal
Non-Konvensi), the safety chapters of the shipping law, and related ministerial
regulations. All sources are public documents from peraturan.go.id and JDIH.
IMO conventions and class rules are out of scope until their licensing is clear.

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
    4. citation verifier: cited provision was retrieved and the quote matches
       → otherwise regenerate or refuse
```

No Python at runtime: models are served by Ollama (chat, embeddings) and the llama.cpp
server (reranker), and Go talks to them over HTTP. Python is only used to fine-tune the
model in Colab (`training/`).

| Path | What it is |
| --- | --- |
| `internal/parser` | Regulation text → provisions (`Pasal 12 ayat (3)`) |
| `internal/citation` | Deterministic citation verifier |
| `internal/llm` | Model interfaces; the provider is a config choice |
| `internal/infra/ollama` | Ollama client (chat, embeddings) |
| `migrations` | PostgreSQL schema |
| `eval` | Golden set format for the eval runner |
| `training` | Colab T4 notebook for QLoRA fine-tuning |

## Getting started

Requirements: Go 1.27+, Docker, and `pdftotext` (poppler-utils).

```sh
cp .env.example .env
make up        # postgres + pgvector, ollama, reranker
make models    # pull bge-m3 and qwen3:1.7b
make test

# Parse a regulation into provisions (one JSON object per line)
pdftotext -layout KM_65_2009.pdf km65.txt
go run ./cmd/jangkar parse -reg "KM 65 Tahun 2009" km65.txt
```

## Retrieval correctness

Three rules keep answers grounded. All of them fail *closed*: when in doubt, the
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

## Roadmap

- [x] Pasal / ayat parser
- [x] Citation verifier
- [x] Ollama client, schema, local stack
- [ ] Ingest command: PDF → provisions → embeddings → PostgreSQL
- [ ] Hybrid retrieval and reranking
- [ ] Answer endpoint with verify-and-retry
- [ ] Eval runner (recall@k, citation accuracy, refusal accuracy) gated in CI
- [ ] Amendment graph (mengubah / mencabut) and status display
- [ ] Training dataset generator (provisions + distractors + refusals → JSONL)
- [ ] Fine-tuned model compared against the base model on the golden set
- [ ] Web UI, then a Telegram bot

## Known limitations

- Amendment regulations that wrap changed articles in `Pasal I` / `Pasal II` are not
  parsed correctly yet.
- Scanned PDFs need OCR before parsing.
