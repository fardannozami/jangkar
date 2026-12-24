package postgres

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/fardannozami/jangkar/internal/domain"
)

func TestGrantApp(t *testing.T) {
	owner := newStore(t)
	ctx := context.Background()
	addRegulation(t, owner, domain.RegulationID{Jenis: "PM", Nomor: "1", Tahun: 2020}, "berlaku",
		domain.Provision{Regulation: "PM 1 Tahun 2020", Pasal: "1", Text: "Kapal wajib laik laut."})

	name := fmt.Sprintf("app_%d", time.Now().UnixNano())
	u, err := url.Parse(owner.pool.Config().ConnString())
	must(t, err)
	appURL := func(password string) string {
		c := *u
		c.User = url.UserPassword(name, password)
		return c.String()
	}
	must(t, owner.GrantApp(ctx, appURL("first")))
	t.Cleanup(func() {
		_, _ = owner.pool.Exec(ctx, "DROP OWNED BY "+name)
		if _, err := owner.pool.Exec(ctx, "DROP ROLE "+name); err != nil {
			t.Error(err)
		}
	})
	const password = `it's "odd" %s` // must survive quoting
	must(t, owner.GrantApp(ctx, appURL(password)))

	app, err := Open(ctx, appURL(password))
	must(t, err)
	defer app.Close()

	// Everything the server does.
	must(t, app.Ping(ctx))
	got, err := app.Search(ctx, SearchQuery{Text: "laik laut", Embedding: embedding(0), Limit: 5})
	must(t, err)
	if len(got) != 1 {
		t.Errorf("found %d provisions, want 1", len(got))
	}
	_, err = app.Regulations(ctx)
	must(t, err)
	must(t, app.LogQuery(ctx, QueryLog{Question: "q", Answer: map[string]string{}}))
	n, err := app.PurgeQueryLogs(ctx, -time.Hour)
	must(t, err)
	if n != 1 {
		t.Errorf("purged %d logs, want 1", n)
	}

	// Nothing else.
	for _, sql := range []string{
		"UPDATE regulations SET status = 'berlaku'",
		"DELETE FROM provisions",
		"UPDATE query_logs SET pertanyaan = ''",
		"CREATE TABLE x (id int)",
		"CREATE ROLE y",
		"COPY (SELECT 1) TO PROGRAM 'true'",
	} {
		if _, err := app.pool.Exec(ctx, sql); err == nil {
			t.Errorf("%s: want permission denied", sql)
		}
	}
}

func TestGrantAppRejects(t *testing.T) {
	owner := newStore(t)
	cfg := owner.pool.Config().ConnConfig
	for _, u := range []string{"postgres://nopassword@localhost/x", "::", owner.pool.Config().ConnString()} {
		if err := owner.GrantApp(context.Background(), u); err == nil {
			t.Errorf("accepted %q", u)
		}
	}
	if _, err := pgx.ConnectConfig(context.Background(), cfg); err != nil {
		t.Errorf("the owner can no longer log in: %v", err)
	}
}
