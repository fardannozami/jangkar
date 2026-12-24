package dataset

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/fardannozami/jangkar/internal/answer"
	"github.com/fardannozami/jangkar/internal/citation"
	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/llm"
)

const (
	regA = "PM 98 Tahun 2098"
	regB = "PM 99 Tahun 2099"
)

func prov(reg, pasal, ayat, text string) domain.Provision {
	return domain.Provision{Regulation: reg, Pasal: pasal, Ayat: ayat, Text: text}
}

// corpus is fictional on purpose.
func corpus() []domain.Provision {
	var ps []domain.Provision
	for i, reg := range []string{regA, regB} {
		x := []string{"Barang", "Ikan"}[i]
		ps = append(ps,
			prov(reg, "1", "", "Dalam Peraturan Menteri ini yang dimaksud dengan:\n1. Kapal "+x+" adalah kapal yang mengangkut muatan "+strings.ToLower(x)+" di perairan.\n2. Syahbandar "+x+", yang selanjutnya disebut SB, adalah pejabat pemerintah di pelabuhan "+x+"."),
			prov(reg, "2", "1", "Setiap Nakhoda Kapal "+x+" wajib melaporkan kedatangan kapal kepada petugas."),
			prov(reg, "2", "2", "Laporan sebagaimana dimaksud pada ayat (1) disampaikan secara tertulis."),
			prov(reg, "3", "", "Pemilik Kapal "+x+" dilarang mengubah tanda selar tanpa persetujuan."),
			prov(reg, "4", "", "Setiap orang yang membuang limbah "+x+" ke laut dipidana dengan pidana penjara paling lama 3 (tiga) tahun."),
			prov(reg, "5", "", "Sertifikat Keselamatan "+x+" berlaku selama 5 (lima) tahun."),
			prov(reg, "6", "", "Dokumen muatan "+x+" meliputi:\na. manifes;\nb. konosemen; dan\nc. daftar penumpang."),
			prov(reg, "7", "", "Ketentuan lebih lanjut mengenai tata cara pengukuran Kapal "+x+" diatur dengan Peraturan Direktur Jenderal."),
			prov(reg, "8", "", "Persetujuan sandar Kapal "+x+" diterbitkan oleh Kepala Pelabuhan."),
		)
	}
	return ps
}

func options() Options {
	return Options{Seed: 7, ValRegulations: []string{regB}, RefusalRatio: 0.25, MaxDistractors: 4}
}

func parse(t *testing.T, e Example) (question string, shown string, a citation.Answer) {
	t.Helper()
	if len(e.Messages) != 3 || e.Messages[0] != (llm.Message{Role: llm.System, Content: answer.SystemPrompt}) ||
		e.Messages[1].Role != llm.User || e.Messages[2].Role != llm.Assistant {
		t.Fatalf("unexpected messages: %+v", e.Messages)
	}
	dec := json.NewDecoder(strings.NewReader(e.Messages[2].Content))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		t.Fatal(err)
	}
	shown, question, _ = strings.Cut(e.Messages[1].Content, "\nPERTANYAAN: ")
	return question, shown, a
}

func TestGenerateGroundedAndSplit(t *testing.T) {
	ps := corpus()
	train, val, err := Generate(ps, options())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for side, examples := range map[string][]Example{regA: train, regB: val} {
		other := regB
		if side == regB {
			other = regA
		}
		refusals := 0
		for _, e := range examples {
			q, shown, a := parse(t, e)
			if seen[q] {
				t.Errorf("question repeated: %s", q)
			}
			seen[q] = true
			if strings.Contains(shown, other) {
				t.Errorf("%s leaks into the %s side", other, side)
			}
			if !strings.Contains(shown, "### regulation: ") {
				t.Errorf("no provisions shown for %q", q)
			}
			if a.Refused {
				refusals++
				if e.Messages[2].Content != `{"refused":true,"citations":[],"text":""}` {
					t.Errorf("refusal = %s", e.Messages[2].Content)
				}
				continue
			}
			if res := citation.Verify(a, ps); !res.Valid() {
				t.Errorf("%q: %v", q, res.Problems)
			}
			c := a.Citations[0]
			if !strings.Contains(shown, "### regulation: "+c.Regulation+" | path: "+c.Path+"\n") || !strings.Contains(shown, c.Quote) {
				t.Errorf("cited provision is not shown: %+v", c)
			}
			if n := strings.Count(shown, "### regulation"); n > 5 {
				t.Errorf("%d provisions shown, want at most 5", n)
			}
		}
		if len(examples) < 8 || refusals == 0 || refusals == len(examples) {
			t.Errorf("%s: %d examples, %d refusals", side, len(examples), refusals)
		}
	}
}

func TestSourcePositionVaries(t *testing.T) {
	train, val, err := Generate(corpus(), options())
	if err != nil {
		t.Fatal(err)
	}
	first, later := 0, 0
	for _, e := range append(train, val...) {
		_, shown, a := parse(t, e)
		if a.Refused || strings.Count(shown, "### ") < 2 {
			continue
		}
		head := fmt.Sprintf("### regulation: %s | path: %s\n", a.Citations[0].Regulation, a.Citations[0].Path)
		if strings.Index(shown, "### ") == strings.Index(shown, head) {
			first++
		} else {
			later++
		}
	}
	if first == 0 || later == 0 {
		t.Errorf("source first %d times, later %d times", first, later)
	}
}

func TestDeterministic(t *testing.T) {
	run := func(seed int64) string {
		o := options()
		o.Seed = seed
		train, val, err := Generate(corpus(), o)
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if err := WriteJSONL(&b, append(train, val...)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	if run(1) != run(1) {
		t.Error("same seed, different output")
	}
	if run(1) == run(2) {
		t.Error("the seed has no effect")
	}
}

func TestOptionErrors(t *testing.T) {
	for name, change := range map[string]func(*Options){
		"unknown regulation": func(o *Options) { o.ValRegulations = []string{"PM 1 Tahun 2001"} },
		"empty validation":   func(o *Options) { o.ValRegulations = nil },
		"empty training":     func(o *Options) { o.ValRegulations = []string{regA, regB} },
		"ratio":              func(o *Options) { o.RefusalRatio = 1 },
		"distractors":        func(o *Options) { o.MaxDistractors = -1 },
	} {
		o := options()
		change(&o)
		if _, _, err := Generate(corpus(), o); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	o := options()
	o.ValRegulations = []string{"pm nomor 99 tahun 2099"}
	if _, _, err := Generate(corpus(), o); err != nil {
		t.Errorf("long regulation name: %v", err)
	}
}

func TestGoldenQuestionsAreExcluded(t *testing.T) {
	train, val, err := Generate(corpus(), options())
	if err != nil {
		t.Fatal(err)
	}
	var golden []string
	for _, e := range append(train, val...) {
		q, _, _ := parse(t, e)
		golden = append(golden, strings.ToUpper(q)+" ")
	}
	s := newQuestionSet(golden)
	for _, g := range golden {
		if s.add(g) {
			t.Errorf("golden question accepted: %s", g)
		}
	}
	s = newQuestionSet([]string{"Apa kewajiban nakhoda kapal barang?"})
	for q, want := range map[string]bool{
		"Apa saja kewajiban Nakhoda Kapal Barang menurut PM 98 Tahun 2098?": false,
		"Apa kewajiban setiap Nakhoda kapal barang?":                        false,
		"Apa kewajiban pemilik pelabuhan?":                                  true,
	} {
		if got := s.add(q); got != want {
			t.Errorf("add(%q) = %v, want %v", q, got, want)
		}
	}

	o := options()
	o.GoldenQuestions = []string{"apa itu kapal ikan"}
	_, val, err = Generate(corpus(), o)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range val {
		q, _, _ := parse(t, e)
		if w := contentWords(bareQuestion(q)); len(w) == 2 && w["kapal"] && w["ikan"] {
			t.Errorf("near-golden question kept: %s", q)
		}
	}
}

func TestRefusalContextDoesNotAnswer(t *testing.T) {
	ps := corpus()
	// The same rule in another regulation, reworded a little.
	ps = append(ps, prov("PM 97 Tahun 2097", "9", "", "Nakhoda Kapal Barang harus segera melaporkan kedatangan kapal kepada petugas pelabuhan."),
		prov("PM 97 Tahun 2097", "10", "", "Kapal Barang adalah kapal niaga untuk barang."))
	units := makeUnits(ps)
	source := units[1]
	c := candidate{source: source, qa: qa{kind: obligation, topic: "Setiap Nakhoda Kapal Barang", quote: source.body,
		content: contentWords(normalize(source.body)), question: "Apa kewajiban setiap Nakhoda Kapal Barang?"}}
	def := candidate{source: units[0], qa: qa{kind: definition, topic: "Kapal Barang", question: "Apa itu Kapal Barang?"}}
	rng := rand.New(rand.NewPCG(1, 1))
	for range 200 {
		for _, p := range distractors(rng, units, c, 8, true) {
			if p.Pasal == "9" || (p.Regulation == regA && p.Pasal == "2") {
				t.Fatalf("refusal shows an answer: %s %s", p.Regulation, p.Path())
			}
		}
		for _, p := range distractors(rng, units, def, 8, true) {
			if p.Pasal == "10" || (p.Regulation == regA && p.Pasal == "1") {
				t.Fatalf("refusal shows a definition: %s %s", p.Regulation, p.Path())
			}
		}
	}
}

func TestBuild(t *testing.T) {
	tests := []struct {
		name, text string
		kind       kind
		contains   string // in the question; empty means no question
		answer     string // when it differs from the text
	}{
		{"obligation", "Setiap Nakhoda wajib berada di kapal selama berlayar, kecuali dalam keadaan darurat.", obligation, "etiap Nakhoda", ""},
		{"prohibition", "Setiap orang dilarang berada di anjungan, kecuali dengan izin Nakhoda.", prohibition, "etiap orang", ""},
		{"sanction drops the cross reference", "Setiap orang yang berlayar tanpa izin sebagaimana dimaksud dalam Pasal 5 ayat (1) dipidana dengan pidana penjara paling lama 2 (dua) tahun.",
			sanction, "setiap orang yang berlayar tanpa izin", "Setiap orang yang berlayar tanpa izin dipidana dengan pidana penjara paling lama 2 (dua) tahun."},
		{"authority", "Persetujuan berlayar diterbitkan oleh Syahbandar.", authority, "ersetujuan berlayar", ""},
		{"competence", "Syahbandar berwenang memeriksa dokumen kapal, surat, dan warta kapal.", authority, "yahbandar", ""},
		{"validity", "Sertifikat keselamatan berlaku selama 5 (lima) tahun.", timeLimit, "ertifikat keselamatan", ""},
		{"deadline", "Pemilik kapal wajib melaporkan perubahan data paling lambat 14 (empat belas) hari sejak perubahan.", timeLimit, "emilik kapal wajib melaporkan perubahan data", ""},
		{"list", "Kelengkapan kapal meliputi:\na. jangkar; dan\nb. rantai.", listing, "elengkapan kapal", "Kelengkapan kapal meliputi: a. jangkar; dan b. rantai."},
		{"requirements", "Baju penolong harus memenuhi persyaratan:\na. berwarna jingga; dan\nb. dilengkapi peluit.", listing, "aju penolong", "Baju penolong harus memenuhi persyaratan: a. berwarna jingga; dan b. dilengkapi peluit."},
		{"condition", "Dalam hal terjadi kebakaran, Nakhoda wajib membunyikan alarm.", obligation, "alam hal terjadi kebakaran", ""},
		{"delegation", "Ketentuan lebih lanjut mengenai tata cara pengukuran sebagaimana dimaksud pada ayat (1) diatur dengan Peraturan Menteri.",
			regulated, "tata cara pengukuran", "Ketentuan lebih lanjut mengenai tata cara pengukuran diatur dengan Peraturan Menteri."},
		{"vague subject", "Kewajiban sebagaimana dimaksud pada ayat (1) harus dilaksanakan segera.", 0, "", ""},
		{"exception by reference", "Setiap kapal wajib berlabuh kecuali sebagaimana dimaksud pada ayat (2).", 0, "", ""},
		{"widened by removing the reference", "Setiap orang yang melanggar ketentuan sebagaimana dimaksud dalam Pasal 5 dipidana dengan pidana denda.", 0, "", ""},
		{"other article", "Pemilik kapal wajib memenuhi ketentuan Pasal 7.", 0, "", ""},
		{"not an obligation", "Kapal yang tidak wajib diukur dapat didaftarkan.", 0, "", ""},
		{"nothing to ask", "Peraturan Menteri ini mulai berlaku pada tanggal diundangkan.", 0, "", ""},
		{"scan errors", "Setiap Orang wajib memenuhi Perizinan Berrrsaha dari Pemerintah.", 0, "", ""},
		{"incomplete sentence", "Setiap kapal wajib memiliki jangkar dan", 0, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := prov(regA, "9", "", tt.text)
			for seed := range uint64(20) {
				b := newBuilder(rand.New(rand.NewPCG(seed, 0)), []domain.Provision{p})
				var got []qa
				for _, st := range statements(p.Text) {
					if q, ok := b.build(st); ok {
						got = append(got, q)
					}
				}
				if tt.contains == "" {
					if len(got) > 0 {
						t.Fatalf("unexpected question %q", got[0].question)
					}
					continue
				}
				if len(got) != 1 || got[0].kind != tt.kind || !strings.Contains(got[0].question, tt.contains) {
					t.Fatalf("got %+v", got)
				}
				want := tt.answer
				if want == "" {
					want = tt.text
				}
				if got[0].text != want || got[0].quote != tt.text {
					t.Fatalf("text %q, quote %q", got[0].text, got[0].quote)
				}
			}
		})
	}
}

func TestYesNoAnswers(t *testing.T) {
	p := prov(regA, "9", "", "Kapal asing dilarang mengangkut penumpang antarpulau. Setiap kapal wajib memiliki jangkar.")
	texts := map[string]bool{}
	for seed := range uint64(60) {
		b := newBuilder(rand.New(rand.NewPCG(seed, 0)), []domain.Provision{p})
		for _, st := range statements(p.Text) {
			q, ok := b.build(st)
			if !ok {
				t.Fatalf("no question for %q", st.raw)
			}
			texts[q.text] = true
		}
	}
	for _, want := range []string{"Tidak. Kapal asing dilarang mengangkut penumpang antarpulau.", "Ya, setiap kapal wajib memiliki jangkar."} {
		if !texts[want] {
			t.Errorf("never answered %q", want)
		}
	}
}

func TestLongProvisionIsExcerptedAndBounded(t *testing.T) {
	ps := corpus()
	var long strings.Builder
	long.WriteString("Dalam Peraturan Menteri ini yang dimaksud dengan:")
	for i := range 80 {
		fmt.Fprintf(&long, "\n%d. Alat Kode%c%c adalah perlengkapan khusus nomor %d yang dipasang pada bagian tertentu kapal niaga.", i+1, 'a'+i/26, 'a'+i%26, i+1)
	}
	ps = append(ps, prov(regA, "20", "", long.String()))
	for i := range 40 {
		ps = append(ps, prov(regA, fmt.Sprint(30+i), "", strings.Repeat(fmt.Sprintf("Uraian teknis butir%d disusun rapi. ", i), 70)))
	}
	o := options()
	o.MaxDistractors = 10
	train, _, err := Generate(ps, o)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range train {
		if n := e.chars(); n > maxExampleChars {
			t.Errorf("example has %d characters", n)
		}
		if _, _, a := parse(t, e); !a.Refused && a.Citations[0].Path == "Pasal 20" {
			found++
			if strings.Contains(e.Messages[1].Content, "nomor 1 yang") && strings.Contains(e.Messages[1].Content, "nomor 80 yang") {
				t.Error("long provision is not excerpted")
			}
		}
	}
	if found == 0 || found > maxPerProvision {
		t.Errorf("%d examples from the long provision", found)
	}
}

func TestAmbiguousCitationsAreDropped(t *testing.T) {
	units := makeUnits([]domain.Provision{prov(regA, "1", "", "Teks satu."), prov(regA, "1", "", "Teks dua."), prov(regA, "2", "", "Teks tiga."), prov(regA, "2", "", "Teks tiga.")})
	if len(units) != 1 || units[0].full.Pasal != "2" {
		t.Errorf("units = %+v", units)
	}
}

func TestWriteJSONLKeepsText(t *testing.T) {
	var b bytes.Buffer
	if err := WriteJSONL(&b, []Example{{Messages: []llm.Message{{Role: llm.User, Content: "<a> & b\nc"}}}}); err != nil {
		t.Fatal(err)
	}
	if got, want := b.String(), `{"messages":[{"role":"user","content":"<a> & b\nc"}]}`+"\n"; got != want {
		t.Errorf("got %s", got)
	}
}
