package eval_test

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/parser"
)

type entry struct {
	Regulation string `json:"regulation"`
	Status     string `json:"status"`
	File       string `json:"file"`
	SHA256     string `json:"sha256"`
	Amends     []struct {
		Regulation string               `json:"regulation"`
		Tipe       domain.AmendmentType `json:"tipe"`
		Changes    []domain.PasalChange `json:"changes"`
	} `json:"amends"`
}

type source struct {
	Regulation string `json:"regulation"`
	Path       string `json:"path"`
}

// change is one article of a regulation that another one rewrote or revoked.
type change struct {
	domain.PasalChange
	by domain.RegulationID
}

type corpus struct {
	entries    []entry
	provisions map[source]domain.Provision
	changes    map[string][]change // by amended regulation
	amends     map[string][]string // regulation → regulations it amends
}

func loadCorpus(t *testing.T) corpus {
	t.Helper()
	raw, err := os.ReadFile("../corpus/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	c := corpus{
		provisions: map[source]domain.Provision{},
		changes:    map[string][]change{},
		amends:     map[string][]string{},
	}
	if err := json.Unmarshal(raw, &c.entries); err != nil {
		t.Fatal(err)
	}
	for _, e := range c.entries {
		text, err := os.ReadFile(filepath.Join("../corpus", e.File))
		if err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(text); hex.EncodeToString(sum[:]) != e.SHA256 {
			t.Errorf("%s: sha256 of %s does not match the manifest", e.Regulation, e.File)
		}
		doc, err := parser.ParseDocument(bytes.NewReader(text), e.Regulation)
		if err != nil {
			t.Fatalf("%s: %v", e.Regulation, err)
		}
		for _, p := range doc.Provisions {
			key := source{e.Regulation, p.Path()}
			if _, dup := c.provisions[key]; dup {
				t.Errorf("%s: %s is not unique", e.Regulation, key.Path)
			}
			c.provisions[key] = p
		}
		id, err := domain.ParseRegulationID(e.Regulation)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range e.Amends {
			changes := a.Changes
			if changes == nil {
				changes = doc.Changes
			}
			for _, pc := range changes {
				c.changes[a.Regulation] = append(c.changes[a.Regulation], change{pc, id})
			}
			c.amends[e.Regulation] = append(c.amends[e.Regulation], a.Regulation)
		}
	}
	return c
}

// superseded mirrors the provisions_superseded view of the database.
func (c corpus) superseded(t *testing.T, p domain.Provision) bool {
	t.Helper()
	own, err := domain.ParseRegulationID(p.Regulation)
	if err != nil {
		t.Fatal(err)
	}
	covers := func(ch change, pasal string) bool {
		return ch.Pasal == pasal && (ch.Ayat == "" || p.Ayat == "" || ch.Ayat == p.Ayat)
	}
	for _, ch := range c.changes[p.Regulation] {
		if covers(ch, p.Pasal) {
			return true
		}
	}
	for _, target := range c.amends[p.Regulation] {
		for _, ch := range c.changes[target] {
			later := ch.by != own && cmp.Compare(ch.by.Tahun, own.Tahun) >= 0
			if later && p.TargetPasal != "" && covers(ch, p.TargetPasal) {
				return true
			}
		}
	}
	return false
}

func TestGolden(t *testing.T) {
	c := loadCorpus(t)
	status := map[string]string{}
	for _, e := range c.entries {
		status[e.Regulation] = e.Status
	}

	raw, err := os.ReadFile("golden.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	ids, questions := map[string]bool{}, map[string]bool{}
	answerable, refuse := 0, 0
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var g struct {
			ID         string   `json:"id"`
			Question   string   `json:"question"`
			Expected   []source `json:"expected"`
			MustRefuse bool     `json:"must_refuse"`
		}
		if err := json.Unmarshal(line, &g); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		if g.ID == "" || g.Question == "" || ids[g.ID] || questions[g.Question] {
			t.Errorf("%q: empty or duplicate id or question", g.ID)
		}
		ids[g.ID], questions[g.Question] = true, true
		if g.MustRefuse != (len(g.Expected) == 0) {
			t.Errorf("%s: must either refuse or expect sources", g.ID)
		}
		if g.MustRefuse {
			refuse++
		} else {
			answerable++
		}
		for _, want := range g.Expected {
			p, ok := c.provisions[want]
			if !ok {
				t.Errorf("%s: %s %s does not exist in the corpus", g.ID, want.Regulation, want.Path)
				continue
			}
			if s := status[want.Regulation]; s != "berlaku" && s != "diubah" {
				t.Errorf("%s: %s has status %q and is never cited", g.ID, want.Regulation, s)
			}
			if c.superseded(t, p) {
				t.Errorf("%s: %s %s is superseded", g.ID, want.Regulation, want.Path)
			}
		}
	}
	if answerable < 30 || refuse < 10 {
		t.Errorf("got %d answerable and %d refusal questions, want at least 30 and 10", answerable, refuse)
	}
}

// TestCorpusCounts guards against silent loss: a parser change that drops or
// merges provisions of a real regulation must be noticed.
func TestCorpusCounts(t *testing.T) {
	c := loadCorpus(t)
	got := map[string]int{}
	for key := range c.provisions {
		got[key.Regulation]++
	}
	want := map[string]int{
		"UU 17 Tahun 2008": 733,
		"UU 6 Tahun 2023":  219,
		"UU 66 Tahun 2024": 208,
		"PM 39 Tahun 2016": 240,
		"PM 45 Tahun 2021": 97,
		"PM 57 Tahun 2021": 108,
		"PM 7 Tahun 2024":  149,
	}
	for reg, n := range want {
		if got[reg] != n {
			t.Errorf("%s: %d provisions, want %d", reg, got[reg], n)
		}
	}
	if len(got) != len(want) {
		t.Errorf("corpus has %d regulations, want %d", len(got), len(want))
	}

	// Every change must point at an article that exists in the amended text, or
	// the outdated wording would silently stay citable.
	articles := map[source]bool{}
	for _, p := range c.provisions {
		articles[source{p.Regulation, p.Pasal}] = true
	}
	for reg, changes := range c.changes {
		for _, ch := range changes {
			if !articles[source{reg, ch.Pasal}] {
				t.Errorf("%s changes %s Pasal %s, which does not exist", ch.by, reg, ch.Pasal)
			}
		}
	}
}
