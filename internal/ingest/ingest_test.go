package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fardannozami/jangkar/internal/domain"
)

const regText = "BAB I\nKETENTUAN UMUM\nPasal 1\nKapal adalah kendaraan air.\n"

const unclearText = "Pasal I\nBeberapa ketentuan dalam Peraturan Menteri Nomor 9 Tahun 2000 diubah sebagai berikut:\n" +
	"1. Ketentuan Pasal 5 diubah sehingga berbunyi sebagai berikut:\nPasal 5\nIsi baru.\n2. BAB V dihapus.\nPasal II\nMulai berlaku.\n"

func TestLoadCorpus(t *testing.T) {
	if _, err := LoadManifest(context.Background(), "../../corpus/manifest.json"); err != nil {
		t.Fatal(err)
	}
}

func manifest(t *testing.T, entries string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"a.txt": regText, "empty.txt": "tidak ada", "unclear.txt": unclearText, "manifest.json": entries} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "manifest.json")
}

func TestLoadManifestRejects(t *testing.T) {
	const ok = `"regulation":"PM 1 Tahun 2020","judul":"J","url_sumber":"https://x.go.id","file":"a.txt"`
	tests := map[string]string{
		"needs status_checked_at":   `[{` + ok + `,"status":"berlaku"}]`,
		"invalid status":            `[{` + ok + `,"status":"ok"}]`,
		"unknown field":             `[{` + ok + `,"statsu":"berlaku"}]`,
		"sha256 mismatch":           `[{` + ok + `,"sha256":"00"}]`,
		"listed twice":              `[{` + ok + `},{` + ok + `}]`,
		"not in the manifest":       `[{` + ok + `,"amends":[{"regulation":"PM 9 Tahun 2000","tipe":"mencabut"}]}]`,
		"no changed articles found": `[{` + ok + `,"amends":[{"regulation":"PM 9 Tahun 2000","tipe":"mengubah"}]}]`,
		"not understood":            `[{"regulation":"PM 2 Tahun 2020","judul":"J","url_sumber":"https://x.go.id","file":"unclear.txt","amends":[{"regulation":"PM 9 Tahun 2000","tipe":"mengubah"}]}]`,
		"invalid tipe":              `[{` + ok + `,"amends":[{"regulation":"PM 9 Tahun 2000","tipe":"x"}]}]`,
		"invalid change":            `[{` + ok + `,"amends":[{"regulation":"PM 9 Tahun 2000","tipe":"mengubah","changes":[{"pasal":"1","tipe":"x"}]}]}]`,
		"not an http(s) URL":        `[{"regulation":"PM 1 Tahun 2020","judul":"J","url_sumber":"javascript:alert(1)","file":"a.txt"}]`,
		"no provisions found":       `[{"regulation":"PM 1 Tahun 2020","judul":"J","url_sumber":"https://x.go.id","file":"empty.txt"}]`,
	}
	for want, entries := range tests {
		if _, err := LoadManifest(context.Background(), manifest(t, entries)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	docs, err := LoadManifest(context.Background(), manifest(t, `[{`+ok+`}]`))
	if err != nil || len(docs) != 1 || docs[0].Meta.Status != "unknown" || len(docs[0].Provisions) != 1 {
		t.Fatalf("docs = %+v, err = %v", docs, err)
	}
}

type fakeStore struct {
	hash     string
	replaced int
}

func (f *fakeStore) RetireMissing(context.Context, []domain.RegulationID) ([]string, error) {
	return nil, nil
}
func (f *fakeStore) UpsertRegulation(context.Context, domain.Regulation) (string, error) {
	return f.hash, nil
}
func (f *fakeStore) ReplaceProvisions(_ context.Context, _ domain.RegulationID, hash string, _ []domain.Provision, _ [][]domain.Chunk) error {
	f.hash = hash
	f.replaced++
	return nil
}
func (f *fakeStore) ReplaceAmendments(context.Context, domain.RegulationID, map[domain.RegulationID]domain.Amendment) error {
	return nil
}

type fakeEmbedder int

func (dim fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = make([]float32, dim)
	}
	return out, nil
}

func TestRunSkipsUnchangedContent(t *testing.T) {
	docs := []Document{{Provisions: []domain.Provision{{Pasal: "1", Text: "isi"}}}}
	s := &fakeStore{}
	for range 2 {
		if err := New(s, fakeEmbedder(EmbeddingDim), "m").Run(context.Background(), docs); err != nil {
			t.Fatal(err)
		}
	}
	if s.replaced != 1 {
		t.Errorf("content written %d times, want 1", s.replaced)
	}
	if err := New(s, fakeEmbedder(EmbeddingDim), "other").Run(context.Background(), docs); err != nil || s.replaced != 2 {
		t.Errorf("another embedding model must re-embed: %d, %v", s.replaced, err)
	}
	if err := New(&fakeStore{}, fakeEmbedder(3), "m").Run(context.Background(), docs); err == nil {
		t.Error("wrong embedding dimension was accepted")
	}
}

func TestChunkTextsLoseNothing(t *testing.T) {
	p := domain.Provision{Regulation: "PM 1 Tahun 2020", Bab: "BAB I UMUM", Pasal: "1",
		Text: strings.Repeat("1. definisi panjang tentang kapal\n", 80) + strings.Repeat("kata ", 600)}
	var body []string
	for _, c := range chunkTexts(p) {
		head, text, _ := strings.Cut(c, "\n")
		if head != "PM 1 Tahun 2020 Pasal 1 | BAB I UMUM" || len(text) > MaxChunkChars+1 {
			t.Errorf("chunk %q has %d bytes", head, len(text))
		}
		body = append(body, strings.Fields(text)...)
	}
	if got, want := strings.Join(body, " "), strings.Join(strings.Fields(p.Text), " "); got != want {
		t.Error("chunks do not add up to the provision")
	}
}
