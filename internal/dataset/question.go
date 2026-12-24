package dataset

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fardannozami/jangkar/internal/domain"
)

type kind int

const (
	definition kind = iota
	obligation
	prohibition
	sanction
	authority
	right
	regulated
	listing
	timeLimit
	purpose
)

// cues are the words a provision must contain to be able to answer a question
// of that kind. They decide which provisions are unsafe as distractors.
var cues = map[kind][]string{
	obligation:  {"wajib", "harus", "diwajibkan", "kewajiban", "bertanggung", "persyaratan"},
	prohibition: {"dilarang", "larangan", "tidak", "wajib", "harus"},
	sanction:    {"dipidana", "pidana", "sanksi", "denda", "dikenai", "dikenakan"},
	authority:   {"oleh", "berwenang", "kewenangan", "wewenang", "menteri", "syahbandar", "pemerintah", "menetapkan"},
	right:       {"berhak", "hak", "dapat"},
	regulated:   {"diatur", "ditetapkan", "peraturan"},
	listing:     {"meliputi", "terdiri", "mencakup", "berupa", "persyaratan", "wajib", "harus", "paling"},
	timeLimit:   {"hari", "bulan", "tahun", "jam", "waktu"},
	purpose:     {"bertujuan", "tujuan"},
}

// qa is a question with its extractive answer.
type qa struct {
	kind     kind
	question string
	topic    string          // what the question is about; used to judge distractors
	quote    string          // exact substring of the provision text
	content  map[string]bool // content words of the quote
	text     string          // quote as a clean sentence, without internal cross references
}

const (
	maxQuote    = 900 // characters
	maxQuestion = 300
)

var (
	reNumbered = regexp.MustCompile(`^\s*(?:\d+|[a-z])\.\s+`)

	reUnit     = `(?:Pasal\s+\d+[A-Z]?|ayat\s+\(\d+[a-z]?\)|huruf\s+[a-z]\b|angka\s+\d+)`
	reRefs     = reUnit + `(?:(?:\s*,\s*(?:dan\s+|atau\s+)?|\s+(?:dan|atau|dan/atau|sampai\s+dengan|juncto)\s+|\s+)` + reUnit + `)*`
	reCrossRef = regexp.MustCompile(`sebagaimana\s+(?:telah\s+)?(?:dimaksud|dimaksudkan|diatur)\s+(?:dalam|pada|di)\s+` + reRefs)

	// Left over after removing cross references: the sentence is not
	// self-contained, so no standalone answer can be made from it.
	reDangling = regexp.MustCompile(`(?i)\bPasal\b|\bayat\s*\(|\bdimaksud(?:kan)?\b|\btersebut\b|\bdi atas\b|\bberikut ini\b|\bLampiran\b|\.{3}|…|\x{FFFD}`)

	// Scan errors seen in the corpus: "larrra", "Ralryat", "diaL-vr", "Pasal 2O3".
	reOCR = regexp.MustCompile(`danlatau|rrr|lry|Ihp|[a-z][A-Z]|\d[OIl]|[OIl]\d|\b[Il] \(|\(\d+[^\d)\s]*\s`)

	reModal     = regexp.MustCompile(`^(.+?) (wajib|harus) (.+)$`)
	reForbidden = regexp.MustCompile(`^(.+?) dilarang (.+)$`)
	reSanction  = regexp.MustCompile(`^(.+?),? (?:dipidana|diancam dengan pidana) (.+)$`)
	reAdmin     = regexp.MustCompile(`^(.+?) (?:dikenai|dikenakan) sanksi (.+)$`)
	reBy        = regexp.MustCompile(`^(.+?) (ditetapkan|dilaksanakan|diberikan|diterbitkan|dilakukan|diselenggarakan|dikeluarkan|disahkan|ditunjuk) oleh ([^,;:]+)$`)
	reCompetent = regexp.MustCompile(`^(.+?) berwenang (.+)$`)
	reRight     = regexp.MustCompile(`^(.+?) berhak (.+)$`)
	reFurther   = regexp.MustCompile(`^Ketentuan lebih lanjut mengenai (.+?),? diatur (?:dengan|dalam|oleh) (.+)$`)
	reListing   = regexp.MustCompile(`^(.+?) (meliputi|terdiri atas|terdiri dari|mencakup|berupa)\s*:? (.+)$`)
	reRequire   = regexp.MustCompile(`^(.+?) (wajib|harus) memenuhi (?:persyaratan|syarat)\b[^:]*: (.+)$`)
	reValid     = regexp.MustCompile(`^(.+?) berlaku (?:selama|untuk jangka waktu|paling lama) (.+)$`)
	reWithin    = regexp.MustCompile(`^(.+?) (?:dalam jangka waktu|dalam waktu)(?: paling (?:lama|lambat))? \d+ .+$`)
	reLatest    = regexp.MustCompile(`^(.+? (?:wajib|harus) .+?) paling lambat (.+)$`)
	rePurpose   = regexp.MustCompile(`^(.+?) (?:bertujuan|diselenggarakan dengan tujuan)(?: untuk)?\s*:? (.+)$`)
	reCondition = regexp.MustCompile(`^(Dalam hal|Apabila) ([^,]+), ([^,]+?) (wajib|harus|dilarang) (.+)$`)

	reVerb = regexp.MustCompile(`\b(?:di|me|ber)[a-z]{3,}`)
)

// Words a cross reference may not follow: removing it would change the meaning
// ("kecuali sebagaimana dimaksud ...") or widen it ("melanggar ketentuan
// sebagaimana dimaksud ...").
var needsObject = set("kecuali selain oleh dan atau dan/atau dengan untuk dari terhadap atas dalam pada bagi hal tidak yang seperti sesuai di ke ketentuan persyaratan kewajiban larangan")

// A subject may not start with these: it is a clause, not a noun phrase.
var clauseStart = set("dalam untuk pada apabila jika bila selain dengan bagi terhadap berdasarkan kecuali setelah sebelum sebagaimana di dari oleh atas ketentuan tidak yang tanpa guna demi sesuai selama")

// Subjects that say nothing once their cross reference is removed.
var vagueHead = set("kewajiban persyaratan kegiatan hal pelaksanaan penetapan pengaturan pemberian pelanggaran sanksi dokumen permohonan laporan izin pemeriksaan jangka tanggung biaya penyelenggaraan tata")

// Subjects that can act. Others get "ketentuan mengenai", because a seat or a
// certificate does not do anything.
var actors = set(`orang nakhoda pemilik operator awak badan perusahaan menteri pemerintah direktur direktorat syahbandar
	otoritas petugas penyelenggara pejabat pemohon pengelola unit kepala pelaut penumpang pembangun galangan pandu
	organisasi gubernur bupati pengirim pengangkut agen mualim marine inspector surveyor anak pelaksana perwira pegawai`)

// isActor looks past "setiap" and similar openers.
func isActor(s string) bool {
	for _, w := range strings.Fields(strings.ToLower(s)) {
		switch w = strings.Trim(w, ","); w {
		case "setiap", "para", "semua", "seluruh":
		default:
			return actors[w]
		}
	}
	return false
}

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// statement is one self-contained piece of a provision.
type statement struct {
	raw string // exact substring
	def bool   // an item of a definition list
}

// statements splits a provision text into pieces that can be quoted alone.
// Layouts it does not understand yield nothing.
func statements(text string) []statement {
	first, rest, multi := strings.Cut(text, "\n")
	if strings.Contains(first, "yang dimaksud dengan") {
		return definitionItems(rest)
	}
	if multi {
		if !strings.HasSuffix(strings.TrimSpace(first), ":") {
			return nil
		}
		for _, line := range strings.Split(rest, "\n") {
			if !reNumbered.MatchString(line) {
				return nil
			}
		}
		return []statement{{raw: strings.TrimSpace(text)}}
	}
	var out []statement
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '.' {
			continue
		}
		next := strings.TrimLeft(text[i+1:], " ")
		r, _ := utf8.DecodeRuneInString(next)
		if next == "" || (len(next) < len(text[i+1:]) && unicode.IsUpper(r)) {
			if s := strings.TrimSpace(text[start : i+1]); s != "" {
				out = append(out, statement{raw: s})
			}
			start = i + 1
		}
	}
	return out // text after the last full stop is incomplete
}

func definitionItems(list string) []statement {
	var out []statement
	var item []string
	flush := func() {
		if len(item) > 0 {
			raw := strings.Join(item, "\n")
			out = append(out, statement{raw: strings.TrimSpace(raw[len(reNumbered.FindString(raw)):]), def: true})
		}
		item = nil
	}
	top := regexp.MustCompile(`^\s*\d+\.\s`)
	if !top.MatchString(list) {
		top = reNumbered
	}
	for _, line := range strings.Split(list, "\n") {
		if top.MatchString(line) {
			flush()
		} else if len(item) == 0 {
			continue
		}
		item = append(item, line)
	}
	flush()
	return out
}

// cleanSentence joins lines and removes internal cross references. hadRef
// reports whether there were any; ok is false when the rest is not
// self-contained.
func cleanSentence(raw string) (s string, hadRef, ok bool) {
	s = strings.Join(strings.Fields(raw), " ")
	for {
		loc := reCrossRef.FindStringIndex(s)
		if loc == nil {
			break
		}
		hadRef = true
		before, after := strings.TrimRight(s[:loc[0]], " "), s[loc[1]:]
		if strings.HasSuffix(before, ",") {
			before = strings.TrimSuffix(before, ",")
			after = strings.TrimPrefix(after, ",")
		}
		words := strings.Fields(before)
		if len(words) == 0 || needsObject[strings.ToLower(words[len(words)-1])] {
			return "", true, false
		}
		// "Pasal 5 Undang-Undang Nomor ...": a reference to another regulation.
		if next := strings.TrimSpace(after); next != "" && unicode.IsUpper([]rune(next)[0]) {
			return "", true, false
		}
		s = before + after
	}
	if reDangling.MatchString(s) || reOCR.MatchString(raw) {
		return "", hadRef, false
	}
	if n := utf8.RuneCountInString(s); n < 20 || n > maxQuote || strings.Count(s, "(") != strings.Count(s, ")") {
		return "", hadRef, false
	}
	s = strings.TrimRight(s, " ;.") + "."
	first := []rune(s)[0]
	return s, hadRef, unicode.IsUpper(first) || unicode.IsDigit(first)
}

type builder struct {
	rng    *rand.Rand
	proper map[string]bool // words written with a capital inside sentences
}

// newBuilder learns which capitalised words are defined terms ("Nakhoda") and
// which are only capitalised at the start of a sentence ("Setiap").
func newBuilder(rng *rand.Rand, provisions []domain.Provision) *builder {
	b := &builder{rng: rng, proper: map[string]bool{}}
	for _, p := range provisions {
		words := strings.Fields(p.Text)
		for i := 1; i < len(words); i++ {
			prev, _ := utf8.DecodeLastRuneInString(words[i-1])
			before, _ := utf8.DecodeRuneInString(words[i-1])
			if first, _ := utf8.DecodeRuneInString(words[i]); unicode.IsUpper(first) && unicode.IsLower(prev) && unicode.IsLower(before) {
				b.proper[strings.Trim(words[i], ".,;:()")] = true
			}
		}
	}
	return b
}

// inner is s as it is written in the middle of a sentence.
func (b *builder) inner(s string) string {
	word, _, _ := strings.Cut(s, " ")
	r, size := utf8.DecodeRuneInString(s)
	if b.proper[strings.Trim(word, ".,;:()")] || strings.ToUpper(word) == word {
		return s
	}
	return string(unicode.ToLower(r)) + s[size:]
}

func (b *builder) pick(options ...string) string { return options[b.rng.IntN(len(options))] }

// build forms a question for one statement, or returns false when no sensible
// one exists.
func (b *builder) build(st statement) (qa, bool) {
	s, hadRef, ok := cleanSentence(st.raw)
	if !ok {
		return qa{}, false
	}
	var q qa
	if st.def {
		q, ok = b.define(s)
	} else {
		q, ok = b.ask(strings.TrimSuffix(s, "."), hadRef)
	}
	if !ok || utf8.RuneCountInString(q.question) > maxQuestion || utf8.RuneCountInString(st.raw) > maxQuote {
		return qa{}, false
	}
	q.quote = st.raw
	q.content = contentWords(normalize(st.raw))
	if q.text == "" {
		q.text = s
	}
	return q, true
}

func (b *builder) define(s string) (qa, bool) {
	term, _, ok := strings.Cut(s, " adalah ")
	if !ok {
		return qa{}, false
	}
	for _, alias := range []string{", yang selanjutnya", " yang selanjutnya", ", selanjutnya", " selanjutnya"} {
		term, _, _ = strings.Cut(term, alias)
	}
	if n := len(strings.Fields(term)); n == 0 || n > 8 {
		return qa{}, false
	}
	t := b.inner(term)
	return qa{kind: definition, topic: term, question: b.pick(
		"Apa yang dimaksud dengan "+t+"?",
		"Apa definisi "+t+"?",
		"Apa pengertian "+t+"?",
		"Apa itu "+t+"?",
		"Jelaskan pengertian "+t+".",
	)}, true
}

// ask tries the most specific pattern first.
func (b *builder) ask(s string, hadRef bool) (qa, bool) {
	subject := func(x string, maxWords int) bool { return goodSubject(x, maxWords, hadRef) }

	if m := reCondition.FindStringSubmatch(s); m != nil {
		cond, subj := m[1]+" "+m[2], m[3]
		if len(strings.Fields(cond)) > 28 || !subject(subj, 10) {
			return qa{}, false
		}
		k, what := obligation, "yang "+m[4]+" dilakukan oleh "+subj
		if m[4] == "dilarang" {
			k, what = prohibition, "yang dilarang bagi "+subj
		} else if !active(m[5]) || !isActor(subj) {
			return qa{}, false
		}
		return qa{kind: k, topic: m[2] + " " + subj, question: b.pick(
			cond+", apa "+what+"?",
			"Apa "+what+" "+lowerFirst(cond)+"?",
		)}, true
	}
	if m := reFurther.FindStringSubmatch(s); m != nil {
		if n := len(strings.Fields(m[1])); n > 25 || (hadRef && n < 3) || strings.Contains(m[1], ":") {
			return qa{}, false
		}
		return qa{kind: regulated, topic: m[1], question: b.pick(
			"Di mana ketentuan lebih lanjut mengenai "+m[1]+" diatur?",
			"Peraturan apa yang mengatur lebih lanjut mengenai "+m[1]+"?",
			"Dengan apa ketentuan lebih lanjut mengenai "+m[1]+" diatur?",
		)}, true
	}
	if m := reSanction.FindStringSubmatch(s); m != nil {
		if !subject(m[1], 45) {
			return qa{}, false
		}
		who := b.inner(m[1])
		return qa{kind: sanction, topic: m[1], question: b.pick(
			"Apa ancaman pidana bagi "+who+"?",
			"Apa sanksi pidana bagi "+who+"?",
			"Berapa ancaman hukuman untuk "+who+"?",
		)}, true
	}
	if m := reAdmin.FindStringSubmatch(s); m != nil {
		if !subject(m[1], 45) {
			return qa{}, false
		}
		who := b.inner(m[1])
		return qa{kind: sanction, topic: m[1], question: b.pick(
			"Sanksi apa yang dikenakan kepada "+who+"?",
			"Apa sanksi bagi "+who+"?",
		)}, true
	}
	if m := reForbidden.FindStringSubmatch(s); m != nil {
		if !subject(m[1], 16) {
			return qa{}, false
		}
		who := b.inner(m[1])
		if short(m[2]) && b.rng.IntN(2) == 0 {
			return qa{kind: prohibition, topic: m[1] + " " + m[2], text: "Tidak. " + s + ".", question: b.pick(
				"Apakah "+who+" boleh "+m[2]+"?",
				"Bolehkah "+who+" "+m[2]+"?",
			)}, true
		}
		return qa{kind: prohibition, topic: m[1], question: b.pick(
			"Apa yang dilarang bagi "+who+"?",
			"Apa larangan bagi "+who+"?",
			"Apa yang tidak diperbolehkan bagi "+who+"?",
		)}, true
	}
	if m := reLatest.FindStringSubmatch(s); m != nil {
		head := reModal.FindStringSubmatch(m[1])
		if head == nil || !subject(head[1], 14) || len(strings.Fields(m[1])) > 35 || strings.Contains(m[1], ":") {
			return qa{}, false
		}
		return qa{kind: timeLimit, topic: m[1], question: b.pick(
			"Paling lambat kapan "+b.inner(m[1])+"?",
			"Kapan batas waktu "+b.inner(m[1])+"?",
		)}, true
	}
	if m := reValid.FindStringSubmatch(s); m != nil && strings.ContainsAny(m[2], "0123456789") {
		if !subject(m[1], 16) {
			return qa{}, false
		}
		return qa{kind: timeLimit, topic: m[1], question: b.pick(
			"Berapa lama "+b.inner(m[1])+" berlaku?",
			"Berapa lama masa berlaku "+b.inner(m[1])+"?",
		)}, true
	}
	if m := reWithin.FindStringSubmatch(s); m != nil {
		first := strings.ToLower(strings.Fields(m[1])[0])
		if clauseStart[first] || !reVerb.MatchString(m[1]) || len(strings.Fields(m[1])) > 30 || strings.Contains(m[1], ",") || strings.Contains(m[1], "paling") ||
			(hadRef && !subject(strings.Join(strings.Fields(m[1])[:min(3, len(strings.Fields(m[1])))], " "), 3)) {
			return qa{}, false
		}
		return qa{kind: timeLimit, topic: m[1], question: b.pick(
			"Dalam jangka waktu berapa lama "+b.inner(m[1])+"?",
			"Berapa lama batas waktu "+b.inner(m[1])+"?",
		)}, true
	}
	if m := reRequire.FindStringSubmatch(s); m != nil {
		if !subject(m[1], 16) {
			return qa{}, false
		}
		who := b.inner(m[1])
		return qa{kind: listing, topic: m[1], question: b.pick(
			"Apa saja persyaratan "+who+"?",
			"Persyaratan apa saja yang "+m[2]+" dipenuhi "+who+"?",
		)}, true
	}
	if m := reCompetent.FindStringSubmatch(s); m != nil {
		if !subject(m[1], 10) {
			return qa{}, false
		}
		if short(m[2]) && b.rng.IntN(2) == 0 {
			return qa{kind: authority, topic: m[2], question: "Siapa yang berwenang " + m[2] + "?"}, true
		}
		return qa{kind: authority, topic: m[1], question: b.pick(
			"Apa kewenangan "+b.inner(m[1])+"?",
			b.capital(m[1])+" berwenang melakukan apa?",
		)}, true
	}
	if m := reModal.FindStringSubmatch(s); m != nil {
		return b.oblige(s, m[1], m[2], m[3], subject)
	}
	if m := reBy.FindStringSubmatch(s); m != nil {
		if !subject(m[1], 16) || len(strings.Fields(m[3])) > 10 {
			return qa{}, false
		}
		what := b.inner(m[1])
		return qa{kind: authority, topic: m[1], question: b.pick(
			"Oleh siapa "+what+" "+m[2]+"?",
			"Siapa yang berwenang dalam hal "+what+" "+m[2]+"?",
			b.capital(m[1])+" "+m[2]+" oleh siapa?",
		)}, true
	}
	if m := reRight.FindStringSubmatch(s); m != nil {
		if !subject(m[1], 14) {
			return qa{}, false
		}
		return qa{kind: right, topic: m[1], question: b.pick(
			"Apa hak "+b.inner(m[1])+"?",
			b.capital(m[1])+" berhak atas apa?",
		)}, true
	}
	if m := rePurpose.FindStringSubmatch(s); m != nil {
		if !subject(m[1], 12) {
			return qa{}, false
		}
		return qa{kind: purpose, topic: m[1], question: b.pick(
			"Apa tujuan "+b.inner(m[1])+"?",
			"Untuk apa "+b.inner(m[1])+" diselenggarakan?",
		)}, true
	}
	if m := reListing.FindStringSubmatch(s); m != nil {
		// Without a separator there is only one item and no list to ask for.
		if !subject(m[1], 14) || !strings.ContainsAny(m[3], ",;") {
			return qa{}, false
		}
		what := b.inner(m[1])
		return qa{kind: listing, topic: m[1], question: b.pick(
			"Apa saja yang termasuk "+what+"?",
			b.capital(m[1])+" "+m[2]+" apa saja?",
			"Sebutkan cakupan "+what+".",
		)}, true
	}
	return qa{}, false
}

func (b *builder) oblige(s, subj, modal, what string, subject func(string, int) bool) (qa, bool) {
	if !subject(subj, 16) {
		return qa{}, false
	}
	who := b.inner(subj)
	if short(what) && b.rng.IntN(3) == 0 {
		return qa{kind: obligation, topic: subj + " " + what, text: "Ya, " + b.inner(s) + ".",
			question: "Apakah " + who + " " + modal + " " + what + "?"}, true
	}
	q := qa{kind: obligation, topic: subj}
	verb, _, _ := strings.Cut(what, " ")
	switch {
	case strings.HasPrefix(what, "dilengkapi dengan "):
		q.question = b.pick(
			b.capital(subj)+" "+modal+" dilengkapi dengan apa?",
			"Apa yang "+modal+" ada pada "+who+"?",
		)
	case verb == "memiliki" || verb == "mempunyai":
		q.question = b.pick(
			"Apa yang "+modal+" dimiliki oleh "+who+"?",
			b.capital(subj)+" "+modal+" memiliki apa?",
		)
	case verb == "memenuhi":
		by := "untuk"
		if isActor(subj) {
			by = "oleh"
		}
		q.question = "Apa yang " + modal + " dipenuhi " + by + " " + who + "?"
	case active(what) && !isActor(subj):
		q.question = b.pick(
			"Apa ketentuan mengenai "+who+"?",
			"Apa yang "+modal+" dipenuhi untuk "+who+"?",
		)
	case active(what) && modal == "wajib":
		q.question = b.pick(
			"Apa kewajiban "+who+"?",
			"Apa yang wajib dilakukan oleh "+who+"?",
			b.capital(subj)+" wajib melakukan apa?",
		)
	case active(what):
		q.question = "Apa yang harus dilakukan oleh " + who + "?"
	default:
		q.question = b.pick(
			"Apa yang diwajibkan untuk "+who+"?",
			"Apa ketentuan wajib mengenai "+who+"?",
		)
	}
	return q, true
}

func (b *builder) capital(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[size:]
}

func lowerFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[size:]
}

// active reports whether a predicate starts with an active verb, so that
// "wajib dilakukan oleh X" is grammatical.
func active(what string) bool {
	verb, _, _ := strings.Cut(what, " ")
	return strings.HasPrefix(verb, "me") || strings.HasPrefix(verb, "ber")
}

// short predicates can be repeated in a yes/no question. A qualified one
// cannot: "ya" would hide the exception.
func short(what string) bool {
	return len(strings.Fields(what)) <= 12 && !strings.ContainsAny(what, ",;:") &&
		!strings.Contains(what, "kecuali") && !strings.Contains(what, "selain")
}

var reMainVerb = regexp.MustCompile(`(?i) (?:wajib|harus|dilarang|dapat|mempunyai|memiliki|berwenang|berhak|dipidana|adalah|merupakan|berlaku|dilakukan|ditetapkan|dilaksanakan|diatur|ini|itu)(?: |$)`)

// goodSubject accepts a noun phrase that means something out of context.
func goodSubject(s string, maxWords int, hadRef bool) bool {
	words := strings.Fields(s)
	if len(words) == 0 || len(words) > maxWords || strings.ContainsAny(s, ":;") {
		return false
	}
	first, last := strings.ToLower(words[0]), strings.ToLower(words[len(words)-1])
	if clauseStart[strings.Trim(first, ",")] || needsObject[last] || last == "juga" || last == "dapat" || last == "hanya" || unicode.IsDigit([]rune(first)[0]) || last == "secara" || strings.HasSuffix(s, ",") {
		return false
	}
	if hadRef && len(words) < 3 && (vagueHead[first] || !isActor(s)) || last == "tertentu" && len(words) < 4 {
		return false
	}
	if len(words) == 1 && !isActor(s) && first != "kapal" {
		return false // "kekuatan harus ..." makes no sense outside its article
	}
	// A finite verb is fine inside a relative clause ("orang yang dapat ..."),
	// otherwise the split point was wrong.
	head, _, _ := strings.Cut(s, " yang ")
	if reMainVerb.MatchString(" " + head) {
		return false
	}
	return !strings.Contains(s, ",") || slices.ContainsFunc(words, func(w string) bool {
		return w == "dan" || w == "atau" || w == "dan/atau"
	})
}
