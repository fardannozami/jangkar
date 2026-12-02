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
    status          TEXT NOT NULL DEFAULT 'unknown'
                    CHECK (status IN ('berlaku', 'diubah', 'dicabut', 'unknown')),
    status_checked_at TIMESTAMPTZ,              -- last manual check against JDIH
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
CREATE INDEX chunks_tsv_idx ON chunks USING gin (tsv);
CREATE INDEX chunks_trgm_idx ON chunks USING gin (konten gin_trgm_ops);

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
