package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"

	"github.com/fardannozami/jangkar/migrations"
)

// migrationLock serialises concurrent `jangkar migrate` runs.
const migrationLock = 0x6a616e676b6172 // "jangkar"

// Migrate applies the embedded migrations that have not run yet, all in one
// transaction, and returns the names it applied.
func (s *Store) Migrate(ctx context.Context) ([]string, error) {
	names, err := fs.Glob(migrations.FS, "*.sql") // sorted by name
	if err != nil {
		return nil, err
	}

	var applied []string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(migrationLock)); err != nil {
			return err
		}
		var tracked, legacy, legacyCurrent bool
		err := tx.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL,
			to_regclass('regulations') IS NOT NULL,
			to_regclass('chunks_citable') IS NOT NULL`).Scan(&tracked, &legacy, &legacyCurrent)
		if err != nil {
			return err
		}
		if !tracked {
			if _, err := tx.Exec(ctx, `CREATE TABLE schema_migrations (
				name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
				return err
			}
			// Volumes created before this command existed got 0001 from
			// docker-entrypoint-initdb.d.
			if legacy {
				if !legacyCurrent {
					return errors.New("database has an outdated 0001 schema; recreate the volume: docker compose down -v")
				}
				if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ('0001_init.sql')`); err != nil {
					return err
				}
			}
		}

		for _, name := range names {
			var done bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, name).Scan(&done); err != nil {
				return err
			}
			if done {
				continue
			}
			sql, err := fs.ReadFile(migrations.FS, name)
			if err != nil {
				return err
			}
			// No arguments: pgx uses the simple protocol for multi-statement SQL.
			if _, err := tx.Conn().PgConn().Exec(ctx, string(sql)).ReadAll(); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
				return err
			}
			applied = append(applied, name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return applied, nil
}
