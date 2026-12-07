CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- One row per regulation document (UU, PP, PM, KM, Perdirjen, ...).
CREATE TABLE regulations (
    id              BIGSERIAL PRIMARY KEY,
    jenis           TEXT NOT NULL,              -- "KM", "PM", "UU", ...
    nomor           TEXT NOT NULL,
    tahun           INT  NOT NULL,
    judul           TEXT NOT NULL,
    url_sumber      TEXT NOT NULL,
    -- 'unknown' means "not checked against JDIH yet". It is deliberately not
    -- citable: retrieval uses an allowlist (see `citable`), so an unchecked
    -- document that may already be revoked can never reach an answer.
    -- Do not default this to 'berlaku': that is a legal claim, not a fact.
    status          TEXT NOT NULL DEFAULT 'unknown'
                    CHECK (status IN ('berlaku', 'diubah', 'dicabut', 'unknown')),
    status_checked_at TIMESTAMPTZ,              -- last manual check against JDIH
    -- Single source of truth for "may this regulation be cited?". Derived, so
    -- callers cannot re-invent the rule; in particular never use the denylist
    -- `status <> 'dicabut'`, which silently keeps 'unknown' rows.
    citable         BOOLEAN GENERATED ALWAYS AS (status IN ('berlaku', 'diubah')) STORED,
    UNIQUE (jenis, nomor, tahun)
);

-- Smallest citable unit: a pasal, or one ayat of a pasal.
CREATE TABLE provisions (
    id            BIGSERIAL PRIMARY KEY,
    regulation_id BIGINT NOT NULL REFERENCES regulations(id) ON DELETE CASCADE,
    bab           TEXT,
    bagian        TEXT,
    paragraf      TEXT,
    pasal         TEXT NOT NULL,
    ayat          TEXT NOT NULL DEFAULT '',
    teks          TEXT NOT NULL,
    ordinal       INT  NOT NULL,                -- position in the document
    UNIQUE (regulation_id, pasal, ayat)
);

-- Retrieval units. 1024 dimensions matches bge-m3 and Qwen3-Embedding-0.6B;
-- changing the embedding model means re-embedding every chunk.
CREATE TABLE chunks (
    id           BIGSERIAL PRIMARY KEY,
    provision_id BIGINT NOT NULL REFERENCES provisions(id) ON DELETE CASCADE,
    konten       TEXT NOT NULL,
    embedding    vector(1024),
    tsv          tsvector GENERATED ALWAYS AS (to_tsvector('simple', konten)) STORED
);
CREATE INDEX chunks_embedding_idx ON chunks USING hnsw (embedding vector_cosine_ops);
-- The index uses vector_cosine_ops, so queries MUST order by `<=>` (cosine).
-- `<->` (L2) or `<#>` (inner product) do not match the operator class, so the
-- index is skipped and Postgres falls back to a full scan without warning.
--
-- pgvector applies WHERE filters *after* the HNSW scan, so filtering by
-- regulation status can return fewer rows than LIMIT with no error. Set
-- `hnsw.iterative_scan = relaxed_order` on the connection/transaction.
-- See "Retrieval correctness" in README.md.
CREATE INDEX chunks_tsv_idx ON chunks USING gin (tsv);
CREATE INDEX chunks_trgm_idx ON chunks USING gin (konten gin_trgm_ops);

-- Chunks whose regulation may be cited. Query this view instead of `chunks` so
-- the status filter cannot be forgotten; it also makes the rule explicit at the
-- call site instead of repeating `r.citable` (or worse, a `<> 'dicabut'` test).
CREATE VIEW chunks_citable AS
SELECT
    c.id,
    c.provision_id,
    c.konten,
    c.embedding,
    c.tsv,
    p.regulation_id,
    p.pasal,
    p.ayat,
    r.jenis,
    r.nomor,
    r.tahun,
    r.status
FROM chunks c
JOIN provisions p ON p.id = c.provision_id
JOIN regulations r ON r.id = p.regulation_id
WHERE r.citable;

-- "source mengubah/mencabut target" (whole regulation or one provision).
CREATE TABLE amendments (
    id                  BIGSERIAL PRIMARY KEY,
    source_reg_id       BIGINT NOT NULL REFERENCES regulations(id) ON DELETE CASCADE,
    target_reg_id       BIGINT NOT NULL REFERENCES regulations(id) ON DELETE CASCADE,
    target_provision_id BIGINT REFERENCES provisions(id) ON DELETE CASCADE,
    tipe                TEXT NOT NULL CHECK (tipe IN ('mengubah', 'mencabut'))
);

CREATE TABLE query_logs (
    id              BIGSERIAL PRIMARY KEY,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    pertanyaan      TEXT NOT NULL,
    retrieved_ids   BIGINT[] NOT NULL DEFAULT '{}',
    jawaban         JSONB,
    citations_valid BOOLEAN,
    model           TEXT,
    latency_ms      INT
);
