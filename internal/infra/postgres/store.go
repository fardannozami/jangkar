// Package postgres stores regulations and searches them with pgvector,
// full-text and trigram indexes.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fardannozami/jangkar/internal/domain"
)

type Store struct {
	pool *pgxpool.Pool
}

// Open creates the pool. It does not connect until the first query.
func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

// Ping fails when the database is down or has no schema yet.
func (s *Store) Ping(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `SELECT 1 FROM chunks_citable LIMIT 0`)
	return err
}

// UpsertRegulation writes metadata and returns the stored content hash.
func (s *Store) UpsertRegulation(ctx context.Context, r domain.Regulation) (contentHash string, err error) {
	err = s.pool.QueryRow(ctx, `
		INSERT INTO regulations (jenis, nomor, tahun, judul, url_sumber, status, status_checked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::date)
		ON CONFLICT (jenis, nomor, tahun) DO UPDATE SET
			judul = EXCLUDED.judul, url_sumber = EXCLUDED.url_sumber,
			status = EXCLUDED.status, status_checked_at = EXCLUDED.status_checked_at
		RETURNING content_hash`,
		r.ID.Jenis, r.ID.Nomor, r.ID.Tahun, r.Judul, r.URLSumber, r.Status, r.StatusCheckedAt).Scan(&contentHash)
	return contentHash, err
}

// RetireMissing makes every regulation outside keep uncitable. Rows and their
// amendments stay: dropping them could make older wording citable again.
func (s *Store) RetireMissing(ctx context.Context, keep []domain.RegulationID) ([]string, error) {
	names := make([]string, len(keep))
	for i, id := range keep {
		names[i] = id.String()
	}
	rows, err := s.pool.Query(ctx, `
		UPDATE regulations SET status = 'unknown', status_checked_at = NULL
		WHERE jenis || ' ' || nomor || ' Tahun ' || tahun <> ALL($1) AND status <> 'unknown'
		RETURNING jenis || ' ' || nomor || ' Tahun ' || tahun`, names)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func regulationID(ctx context.Context, tx pgx.Tx, id domain.RegulationID) (int64, error) {
	var out int64
	err := tx.QueryRow(ctx, `SELECT id FROM regulations WHERE jenis = $1 AND nomor = $2 AND tahun = $3`,
		id.Jenis, id.Nomor, id.Tahun).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("regulation %s is not in the database", id)
	}
	return out, err
}

// ReplaceProvisions swaps the content of a regulation atomically. chunks[i]
// belongs to provisions[i].
func (s *Store) ReplaceProvisions(ctx context.Context, reg domain.RegulationID, hash string,
	provisions []domain.Provision, chunks [][]domain.Chunk) error {
	if len(chunks) != len(provisions) {
		return fmt.Errorf("got chunks for %d of %d provisions", len(chunks), len(provisions))
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		regID, err := regulationID(ctx, tx, reg)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM provisions WHERE regulation_id = $1`, regID); err != nil {
			return err
		}
		for i, p := range provisions {
			var id int64
			err := tx.QueryRow(ctx, `
				INSERT INTO provisions (regulation_id, bab, bagian, paragraf, pasal, angka, target_pasal, ayat, teks, ordinal)
				VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), NULLIF($4, ''), $5, $6, $7, $8, $9, $10) RETURNING id`,
				regID, p.Bab, p.Bagian, p.Paragraf, p.Pasal, p.Angka, p.TargetPasal, p.Ayat, p.Text, i).Scan(&id)
			if err != nil {
				return fmt.Errorf("%s: %w", p.Path(), err)
			}
			for _, c := range chunks[i] {
				if _, err := tx.Exec(ctx, `INSERT INTO chunks (provision_id, konten, embedding) VALUES ($1, $2, $3::text::vector)`,
					id, c.Text, vector(c.Embedding)); err != nil {
					return fmt.Errorf("%s: chunk: %w", p.Path(), err)
				}
			}
		}
		_, err = tx.Exec(ctx, `UPDATE regulations SET content_hash = $2 WHERE id = $1`, regID, hash)
		return err
	})
}

// ReplaceAmendments sets everything `source` does to other regulations.
func (s *Store) ReplaceAmendments(ctx context.Context, source domain.RegulationID,
	targets map[domain.RegulationID]domain.Amendment) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		srcID, err := regulationID(ctx, tx, source)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM amendments WHERE source_reg_id = $1`, srcID); err != nil {
			return err
		}
		const insert = `INSERT INTO amendments (source_reg_id, target_reg_id, target_pasal, target_ayat, tipe)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`
		for target, a := range targets {
			dstID, err := regulationID(ctx, tx, target)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, insert, srcID, dstID, "", "", string(a.Tipe)); err != nil {
				return err
			}
			for _, c := range a.Changes {
				if _, err := tx.Exec(ctx, insert, srcID, dstID, c.Pasal, c.Ayat, string(c.Tipe)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// SearchQuery is one hybrid search. Empty parts are skipped.
type SearchQuery struct {
	Text      string    // for trigram similarity
	Terms     []string  // letters and digits only, for full-text search
	Embedding []float32 // for vector search
	Pasal     string    // article named in the question
	Ayat      string
	Limit     int
}

// rrfK is the usual reciprocal rank fusion constant.
const rrfK = 60

// Search runs vector, full-text, trigram and exact article lookup over citable
// chunks and fuses them with reciprocal rank fusion, one row per provision.
func (s *Store) Search(ctx context.Context, q SearchQuery) ([]domain.Candidate, error) {
	var out []domain.Candidate
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// See "Retrieval correctness" in README.md.
		if _, err := tx.Exec(ctx, `SELECT
			set_config('hnsw.iterative_scan', 'relaxed_order', true),
			set_config('hnsw.max_scan_tuples', '20000', true),
			set_config('pg_trgm.word_similarity_threshold', '0.3', true)`); err != nil {
			return err
		}

		type hit struct {
			provision int64
			excerpt   string
		}
		scores := map[int64]float64{}
		excerpt := map[int64]string{}
		var order []int64
		collect := func(weight float64, sql string, args ...any) error {
			rows, err := tx.Query(ctx, sql, args...)
			if err != nil {
				return err
			}
			hits, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (h hit, err error) {
				return h, r.Scan(&h.provision, &h.excerpt)
			})
			if err != nil {
				return err
			}
			seen := map[int64]bool{}
			for _, h := range hits {
				if seen[h.provision] {
					continue // a later chunk of a provision this list already ranked
				}
				seen[h.provision] = true
				if _, ok := scores[h.provision]; !ok {
					order = append(order, h.provision)
					excerpt[h.provision] = h.excerpt
				}
				scores[h.provision] += weight / float64(rrfK+len(seen))
			}
			return nil
		}

		if len(q.Embedding) > 0 {
			// <=> matches vector_cosine_ops; relaxed_order may return slightly
			// unsorted rows, so sort once more outside.
			if err := collect(1, `SELECT provision_id, konten FROM (
					SELECT id, provision_id, konten, embedding <=> $1::text::vector AS d FROM chunks_citable
					WHERE embedding IS NOT NULL
					ORDER BY embedding <=> $1::text::vector LIMIT $2) t ORDER BY d, id`,
				vector(q.Embedding), q.Limit); err != nil {
				return fmt.Errorf("vector search: %w", err)
			}
		}
		if len(q.Terms) > 0 {
			if err := collect(1, `SELECT provision_id, konten FROM chunks_citable, to_tsquery('simple', $1) query
				WHERE tsv @@ query ORDER BY ts_rank_cd(tsv, query, 1) DESC, id LIMIT $2`,
				strings.Join(q.Terms, " | "), q.Limit); err != nil {
				return fmt.Errorf("full-text search: %w", err)
			}
		}
		if q.Text != "" {
			if err := collect(0.5, `SELECT provision_id, konten FROM chunks_citable
				WHERE $1 <% konten ORDER BY word_similarity($1, konten) DESC, id LIMIT $2`,
				q.Text, q.Limit); err != nil {
				return fmt.Errorf("trigram search: %w", err)
			}
		}
		if q.Pasal != "" {
			if err := collect(2, `SELECT provision_id, konten FROM chunks_citable
				WHERE (pasal = $1 OR target_pasal = $1) AND ($2 = '' OR ayat = $2)
				ORDER BY word_similarity($3, konten) DESC, id LIMIT $4`,
				q.Pasal, q.Ayat, q.Text, q.Limit); err != nil {
				return fmt.Errorf("article lookup: %w", err)
			}
		}

		ranked := order
		sortByScore(ranked, scores)
		if len(ranked) > q.Limit {
			ranked = ranked[:q.Limit]
		}
		var err error
		out, err = loadCandidates(ctx, tx, ranked)
		if err != nil {
			return err
		}
		for i := range out {
			out[i].Excerpt = excerpt[out[i].ID]
			out[i].Score = scores[out[i].ID]
		}
		return nil
	})
	return out, err
}

func sortByScore(ids []int64, scores map[int64]float64) {
	// Stable order for equal scores keeps answers repeatable.
	slices.SortFunc(ids, func(a, b int64) int {
		switch {
		case scores[a] > scores[b]:
			return -1
		case scores[a] < scores[b]:
			return 1
		case a < b:
			return -1
		case a > b:
			return 1
		}
		return 0
	})
}

const relationsSQL = `COALESCE((
	SELECT json_agg(json_build_object('Regulation', o.jenis || ' ' || o.nomor || ' Tahun ' || o.tahun, 'Tipe', a.tipe)
		ORDER BY o.tahun, nomor_int(o.nomor))
	FROM amendments a JOIN regulations o ON o.id = a.%s
	WHERE a.%s = r.id AND a.target_pasal = ''), '[]')`

var (
	amendedBySQL = fmt.Sprintf(relationsSQL, "source_reg_id", "target_reg_id")
	amendsSQL    = fmt.Sprintf(relationsSQL, "target_reg_id", "source_reg_id")
)

func loadCandidates(ctx context.Context, tx pgx.Tx, ids []int64) ([]domain.Candidate, error) {
	rows, err := tx.Query(ctx, `
		SELECT p.id, COALESCE(p.bab, ''), COALESCE(p.bagian, ''), COALESCE(p.paragraf, ''),
			p.pasal, p.angka, p.target_pasal, p.ayat, p.teks,
			r.jenis, r.nomor, r.tahun, r.judul, r.url_sumber, r.status,
			to_char(r.status_checked_at, 'YYYY-MM-DD'), `+amendedBySQL+`
		FROM unnest($1::bigint[]) WITH ORDINALITY AS want(id, n)
		JOIN provisions p ON p.id = want.id
		JOIN regulations r ON r.id = p.regulation_id
		ORDER BY want.n`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (c domain.Candidate, err error) {
		p, m := &c.Provision, &c.Meta
		err = row.Scan(&c.ID, &p.Bab, &p.Bagian, &p.Paragraf, &p.Pasal, &p.Angka, &p.TargetPasal, &p.Ayat, &p.Text,
			&m.ID.Jenis, &m.ID.Nomor, &m.ID.Tahun, &m.Judul, &m.URLSumber, &m.Status, &m.StatusCheckedAt, &c.AmendedBy)
		p.Regulation = m.ID.String()
		return c, err
	})
}

// Regulations lists every stored regulation, newest first.
func (s *Store) Regulations(ctx context.Context) ([]domain.RegulationInfo, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.jenis, r.nomor, r.tahun, r.judul, r.url_sumber, r.status,
			to_char(r.status_checked_at, 'YYYY-MM-DD'),
			r.citable AND EXISTS (SELECT 1 FROM chunks_citable c WHERE c.regulation_id = r.id),
			(SELECT count(*) FROM provisions p WHERE p.regulation_id = r.id), `+amendedBySQL+`, `+amendsSQL+`
		FROM regulations r ORDER BY r.tahun DESC, nomor_int(r.nomor) DESC, r.jenis`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r domain.RegulationInfo, err error) {
		err = row.Scan(&r.ID.Jenis, &r.ID.Nomor, &r.ID.Tahun, &r.Judul, &r.URLSumber, &r.Status,
			&r.StatusCheckedAt, &r.Citable, &r.Provisions, &r.AmendedBy, &r.Amends)
		return r, err
	})
}

// QueryLog is one answered question, kept for quality review.
type QueryLog struct {
	Question       string
	RetrievedIDs   []int64
	Answer         any
	CitationsValid *bool
	Model          string
	Latency        time.Duration
}

func (s *Store) LogQuery(ctx context.Context, l QueryLog) error {
	answer, err := json.Marshal(l.Answer)
	if err != nil {
		return err
	}
	ids := l.RetrievedIDs
	if ids == nil {
		ids = []int64{}
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO query_logs (pertanyaan, retrieved_ids, jawaban, citations_valid, model, latency_ms)
		VALUES ($1, $2, $3::jsonb, $4, $5, $6)`,
		l.Question, ids, string(answer), l.CitationsValid, l.Model, l.Latency.Milliseconds())
	return err
}

// PurgeQueryLogs deletes logs older than the retention period.
func (s *Store) PurgeQueryLogs(ctx context.Context, keep time.Duration) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM query_logs WHERE created_at < now() - $1::interval`, keep)
	return tag.RowsAffected(), err
}

// vector renders the pgvector text format; nil becomes NULL.
func vector(v []float32) *string {
	if len(v) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(f), 'g', -1, 32))
	}
	b.WriteByte(']')
	out := b.String()
	return &out
}
