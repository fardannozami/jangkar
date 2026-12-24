package postgres

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/fardannozami/jangkar/internal/domain"
)

// newStore creates a migrated store in a temporary database.
func newStore(t *testing.T) *Store {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("jangkar_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	s, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		admin.Close(ctx)
	})
	if _, err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// embedding points along one axis, so cosine distances are easy to predict.
func embedding(axis int) []float32 {
	v := make([]float32, 1024)
	v[axis] = 1
	return v
}

func addRegulation(t *testing.T, s *Store, id domain.RegulationID, status string, ps ...domain.Provision) {
	t.Helper()
	ctx := context.Background()
	checked := "2026-01-02"
	_, err := s.UpsertRegulation(ctx, domain.Regulation{ID: id, Judul: "Judul " + id.String(),
		URLSumber: "https://example.go.id", Status: status, StatusCheckedAt: &checked})
	must(t, err)
	chunks := make([][]domain.Chunk, len(ps))
	for i, p := range ps {
		chunks[i] = []domain.Chunk{{Text: p.Path() + "\n" + p.Text, Embedding: embedding(i)}}
	}
	must(t, s.ReplaceProvisions(ctx, id, "h", ps, chunks))
}

func paths(cs []domain.Candidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Provision.Regulation+" "+c.Provision.Path())
	}
	slices.Sort(out)
	return out
}

func wantPaths(t *testing.T, s *Store, want ...string) {
	t.Helper()
	got, err := s.Search(context.Background(), SearchQuery{Embedding: embedding(0), Limit: 50})
	must(t, err)
	slices.Sort(want)
	if !slices.Equal(paths(got), want) {
		t.Errorf("citable provisions:\n got  %q\n want %q", paths(got), want)
	}
}

func reg(jenis, nomor string, tahun int) domain.RegulationID {
	return domain.RegulationID{Jenis: jenis, Nomor: nomor, Tahun: tahun}
}

func pasal(n, ayat, text string) domain.Provision {
	return domain.Provision{Pasal: n, Ayat: ayat, Text: text}
}

func TestMigrateTwice(t *testing.T) {
	s := newStore(t)
	applied, err := s.Migrate(context.Background())
	must(t, err)
	if len(applied) != 0 {
		t.Errorf("second run applied %v", applied)
	}
}

func TestOnlyCheckedRegulationsAreCitable(t *testing.T) {
	s := newStore(t)
	for i, status := range []string{"berlaku", "diubah", "dicabut", "unknown"} {
		addRegulation(t, s, reg("PM", fmt.Sprint(i+1), 2020), status, pasal("1", "", "isi "+status))
	}
	wantPaths(t, s, "PM 1 Tahun 2020 Pasal 1", "PM 2 Tahun 2020 Pasal 1")
}

func TestSupersededArticlesAreNotCitable(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	old, first, second := reg("PM", "1", 2020), reg("PM", "9", 2021), reg("PM", "10", 2021)
	amend := func(angka, target, ayat, text string) domain.Provision {
		return domain.Provision{Pasal: "I", Angka: angka, TargetPasal: target, Ayat: ayat, Text: text}
	}
	addOld := func() {
		addRegulation(t, s, old, "diubah", pasal("1", "", "tetap"), pasal("2", "1", "lama"), pasal("2", "2", "lama"),
			pasal("3", "1", "tetap"), pasal("3", "2", "lama"), pasal("4", "", "dihapus"))
	}
	addOld()
	addRegulation(t, s, first, "berlaku", amend("1", "2", "1", "baru"), amend("2", "3", "2", "baru"))
	addRegulation(t, s, second, "berlaku", amend("1", "2", "1", "terbaru"))
	changes := func(cs ...domain.PasalChange) map[domain.RegulationID]domain.Amendment {
		return map[domain.RegulationID]domain.Amendment{old: {Tipe: domain.Mengubah, Changes: cs}}
	}
	must(t, s.ReplaceAmendments(ctx, first, changes(domain.PasalChange{Pasal: "2", Tipe: domain.Mengubah},
		domain.PasalChange{Pasal: "3", Ayat: "2", Tipe: domain.Mengubah}, domain.PasalChange{Pasal: "4", Tipe: domain.Mencabut})))
	must(t, s.ReplaceAmendments(ctx, second, changes(domain.PasalChange{Pasal: "2", Tipe: domain.Mengubah})))

	want := []string{
		"PM 1 Tahun 2020 Pasal 1",
		"PM 1 Tahun 2020 Pasal 3 ayat (1)",
		"PM 9 Tahun 2021 Pasal I angka 2 (Pasal 3 ayat (2))",
		"PM 10 Tahun 2021 Pasal I angka 1 (Pasal 2 ayat (1))", // newer than PM 9, compared as numbers
	}
	wantPaths(t, s, want...)

	// Loading the amended regulation again must not bring old wording back.
	addOld()
	wantPaths(t, s, want...)

	infos, err := s.Regulations(ctx)
	must(t, err)
	if len(infos) != 3 || len(infos[2].AmendedBy) != 2 || len(infos[0].Amends) != 1 || infos[2].Provisions != 6 {
		t.Errorf("unexpected catalogue: %+v", infos)
	}
}

func TestRevokedRegulationIsNotCitable(t *testing.T) {
	s := newStore(t)
	old, repl := reg("KM", "1", 2000), reg("PM", "1", 2020)
	addRegulation(t, s, old, "berlaku", pasal("1", "", "lama")) // status not updated yet
	addRegulation(t, s, repl, "berlaku", pasal("1", "", "baru"))
	must(t, s.ReplaceAmendments(context.Background(), repl,
		map[domain.RegulationID]domain.Amendment{old: {Tipe: domain.Mencabut}}))
	wantPaths(t, s, "PM 1 Tahun 2020 Pasal 1")
	infos, err := s.Regulations(context.Background())
	must(t, err)
	if infos[1].Citable {
		t.Error("revoked regulation is listed as citable")
	}
}

func TestAmendmentsOfRevokedRegulationAreNotCitable(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	base, amending := reg("UU", "1", 2000), reg("UU", "2", 2010)
	addRegulation(t, s, amending, "berlaku", domain.Provision{Pasal: "I", Angka: "1", TargetPasal: "1", Text: "baru"},
		pasal("II", "", "penutup"))
	addRegulation(t, s, base, "dicabut", pasal("1", "", "lama"))
	must(t, s.ReplaceAmendments(ctx, amending, map[domain.RegulationID]domain.Amendment{base: {Tipe: domain.Mengubah}}))
	wantPaths(t, s, "UU 2 Tahun 2010 Pasal II")
	// The same when the status was not updated but the revocation is known.
	repl := reg("UU", "3", 2020)
	addRegulation(t, s, base, "diubah", pasal("1", "", "lama"))
	addRegulation(t, s, repl, "berlaku", pasal("1", "", "pengganti"))
	must(t, s.ReplaceAmendments(ctx, repl, map[domain.RegulationID]domain.Amendment{base: {Tipe: domain.Mencabut}}))
	wantPaths(t, s, "UU 2 Tahun 2010 Pasal II", "UU 3 Tahun 2020 Pasal 1")
}

func TestSameYearAmendmentsOfDifferentKinds(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	base, pm, uu := reg("UU", "1", 2000), reg("PM", "90", 2024), reg("UU", "3", 2024)
	addRegulation(t, s, base, "diubah", pasal("1", "", "lama"))
	for _, id := range []domain.RegulationID{pm, uu} {
		addRegulation(t, s, id, "berlaku", domain.Provision{Pasal: "I", Angka: "1", TargetPasal: "1", Text: "baru"})
		must(t, s.ReplaceAmendments(ctx, id, map[domain.RegulationID]domain.Amendment{
			base: {Tipe: domain.Mengubah, Changes: []domain.PasalChange{{Pasal: "1", Tipe: domain.Mengubah}}}}))
	}
	wantPaths(t, s) // which one is newer cannot be told from the number
}

func TestRetireMissing(t *testing.T) {
	s := newStore(t)
	kept, removed := reg("PM", "1", 2020), reg("PM", "2", 2020)
	addRegulation(t, s, kept, "berlaku", pasal("1", "", "isi"))
	addRegulation(t, s, removed, "berlaku", pasal("1", "", "isi"))
	got, err := s.RetireMissing(context.Background(), []domain.RegulationID{kept})
	must(t, err)
	if !slices.Equal(got, []string{removed.String()}) {
		t.Errorf("retired %q", got)
	}
	wantPaths(t, s, "PM 1 Tahun 2020 Pasal 1")
}

func TestHybridSearch(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addRegulation(t, s, reg("PM", "1", 2020), "berlaku",
		pasal("1", "", "Nakhoda memimpin kapal."),
		pasal("2", "", "Kapal wajib membawa baju penolong."),
		pasal("12", "3", "Sertifikat berlaku lima tahun."))

	first := func(q SearchQuery) domain.Candidate {
		t.Helper()
		q.Limit = 5
		got, err := s.Search(ctx, q)
		must(t, err)
		if len(got) == 0 {
			t.Fatalf("no results for %+v", q)
		}
		return got[0]
	}
	if c := first(SearchQuery{Embedding: embedding(2)}); c.Provision.Pasal != "12" {
		t.Errorf("vector: %s", c.Provision.Path())
	}
	c := first(SearchQuery{Terms: []string{"penolong", "tidakada"}})
	if c.Provision.Pasal != "2" || c.Meta.StatusCheckedAt == nil || *c.Meta.StatusCheckedAt != "2026-01-02" || c.Excerpt == "" {
		t.Errorf("full text: %+v", c)
	}
	if c := first(SearchQuery{Text: "baju penolng"}); c.Provision.Pasal != "2" { // typo
		t.Errorf("trigram: %s", c.Provision.Path())
	}
	if c := first(SearchQuery{Pasal: "12", Ayat: "3", Text: "x"}); c.Provision.Path() != "Pasal 12 ayat (3)" {
		t.Errorf("article lookup: %s", c.Provision.Path())
	}
}

func TestQueryLogRetention(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	valid := true
	must(t, s.LogQuery(ctx, QueryLog{Question: "q", Answer: map[string]string{"a": "b"}, CitationsValid: &valid, Latency: time.Second}))
	n, err := s.PurgeQueryLogs(ctx, time.Hour)
	must(t, err)
	if n != 0 {
		t.Errorf("purged %d fresh rows", n)
	}
	_, err = s.pool.Exec(ctx, `UPDATE query_logs SET created_at = now() - interval '2 hours'`)
	must(t, err)
	if n, err = s.PurgeQueryLogs(ctx, time.Hour); err != nil || n != 1 {
		t.Errorf("purged %d, err %v", n, err)
	}
}
