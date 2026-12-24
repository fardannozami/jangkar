-- Articles rewritten by an amending regulation ("Pasal I angka 3 (Pasal 5)").
ALTER TABLE provisions
    ADD COLUMN angka        TEXT NOT NULL DEFAULT '',
    ADD COLUMN target_pasal TEXT NOT NULL DEFAULT '',
    DROP CONSTRAINT provisions_regulation_id_pasal_ayat_key,
    ADD CONSTRAINT provisions_path_key UNIQUE (regulation_id, pasal, angka, target_pasal, ayat);

-- Hash of the parsed content, chunking and embedding model: lets a repeated
-- ingest skip documents that did not change.
ALTER TABLE regulations ADD COLUMN content_hash TEXT NOT NULL DEFAULT '';

CREATE INDEX chunks_provision_id_idx ON chunks (provision_id);

DROP VIEW chunks_citable;

-- Amendments name the changed article instead of pointing at a provision row.
-- With target_provision_id ... ON DELETE CASCADE, re-ingesting the amended
-- regulation would delete the amendment and make outdated text citable again.
-- Empty target_pasal means the whole regulation.
ALTER TABLE amendments
    DROP COLUMN target_provision_id,
    ADD COLUMN target_pasal TEXT NOT NULL DEFAULT '',
    ADD COLUMN target_ayat  TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT amendments_key UNIQUE (source_reg_id, target_reg_id, target_pasal, target_ayat, tipe),
    ADD CONSTRAINT amendments_not_self CHECK (source_reg_id <> target_reg_id);
CREATE INDEX amendments_target_idx ON amendments (target_reg_id, target_pasal);

-- Sort key for "which regulation is newer" within a year.
CREATE FUNCTION nomor_int(nomor TEXT) RETURNS INT
LANGUAGE sql IMMUTABLE AS
$$ SELECT COALESCE(substring(nomor FROM '\d{1,8}')::int, 0) $$;

-- Provisions whose wording is no longer in force. The status of the amending
-- regulation is ignored on purpose: when in doubt, the old text is not used.
CREATE VIEW provisions_superseded AS
-- The regulation was revoked as a whole.
SELECT p.id
FROM provisions p
JOIN amendments a ON a.target_reg_id = p.regulation_id
WHERE a.target_pasal = '' AND a.tipe = 'mencabut'
UNION
-- The article was rewritten or deleted by another regulation.
SELECT p.id
FROM provisions p
JOIN amendments a ON a.target_reg_id = p.regulation_id AND a.target_pasal = p.pasal
WHERE a.target_ayat = '' OR p.ayat = '' OR a.target_ayat = p.ayat
UNION
-- The article was rewritten by an amendment, then again by a later one.
SELECT p.id
FROM provisions p
JOIN regulations own ON own.id = p.regulation_id
JOIN amendments mine ON mine.source_reg_id = p.regulation_id AND mine.target_pasal = ''
JOIN amendments later ON later.target_reg_id = mine.target_reg_id
    AND later.source_reg_id <> p.regulation_id
    AND later.target_pasal = p.target_pasal
JOIN regulations src ON src.id = later.source_reg_id
WHERE p.target_pasal <> ''
  -- Numbers only order regulations of one kind. Two kinds in the same year
  -- supersede each other, so neither wording is used.
  AND (src.tahun > own.tahun OR src.tahun = own.tahun
       AND (src.jenis <> own.jenis OR nomor_int(src.nomor) >= nomor_int(own.nomor)))
  AND (later.target_ayat = '' OR p.ayat = '' OR later.target_ayat = p.ayat)
UNION
-- The article belongs to a regulation that was itself revoked as a whole.
SELECT p.id
FROM provisions p
JOIN amendments mine ON mine.source_reg_id = p.regulation_id AND mine.target_pasal = ''
JOIN regulations base ON base.id = mine.target_reg_id
WHERE p.target_pasal <> ''
  AND (base.status = 'dicabut' OR EXISTS (
      SELECT 1 FROM amendments a
      WHERE a.target_reg_id = base.id AND a.target_pasal = '' AND a.tipe = 'mencabut'));

-- Chunks that may be cited: the regulation was checked and is in force, and the
-- provision still has its current wording. Always query this, never `chunks`.
CREATE VIEW chunks_citable AS
SELECT
    c.id,
    c.provision_id,
    c.konten,
    c.embedding,
    c.tsv,
    p.regulation_id,
    p.pasal,
    p.angka,
    p.target_pasal,
    p.ayat,
    r.jenis,
    r.nomor,
    r.tahun,
    r.status
FROM chunks c
JOIN provisions p ON p.id = c.provision_id
JOIN regulations r ON r.id = p.regulation_id
WHERE r.citable
  AND NOT EXISTS (SELECT 1 FROM provisions_superseded s WHERE s.id = p.id);
