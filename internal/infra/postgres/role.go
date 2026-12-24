package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// GrantApp creates or updates the role named in appURL and limits it to what
// answering questions needs: read the corpus, and write and expire query logs.
// It cannot change regulations or the schema.
func (s *Store) GrantApp(ctx context.Context, appURL string) error {
	cfg, err := pgx.ParseConfig(appURL)
	if err != nil {
		return errors.New("APP_DATABASE_URL is not a valid PostgreSQL URL") // the cause may quote the password
	}
	if cfg.User == "" || cfg.Password == "" {
		return errors.New("APP_DATABASE_URL needs a user and a password")
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Roles are shared by all databases of a server; two runs must not collide.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(migrationLock)); err != nil {
			return err
		}
		var owner, database string
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT current_user, current_database(),
			EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, cfg.User).Scan(&owner, &database, &exists); err != nil {
			return err
		}
		if owner == cfg.User {
			return errors.New("APP_DATABASE_URL must name another user than DATABASE_URL")
		}
		verb := "CREATE"
		if exists {
			verb = "ALTER"
		}
		// Role statements take no parameters, so PostgreSQL quotes the values.
		var role string
		if err := tx.QueryRow(ctx, `SELECT format('%s ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE
			NOREPLICATION NOBYPASSRLS PASSWORD %L', $1::text, $2::text, $3::text)`,
			verb, cfg.User, cfg.Password).Scan(&role); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, role); err != nil {
			return errors.New("cannot set up the application role") // the cause may quote the password
		}
		user := pgx.Identifier{cfg.User}.Sanitize()
		for _, sql := range []string{
			`GRANT CONNECT ON DATABASE ` + pgx.Identifier{database}.Sanitize() + ` TO ` + user,
			`GRANT USAGE ON SCHEMA public TO ` + user,
			`REVOKE ALL ON ALL TABLES IN SCHEMA public FROM ` + user,
			`GRANT SELECT ON ALL TABLES IN SCHEMA public TO ` + user,
			`GRANT INSERT, DELETE ON query_logs TO ` + user,
			`GRANT USAGE ON SEQUENCE query_logs_id_seq TO ` + user,
		} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("application role: %w", err)
	}
	return nil
}
