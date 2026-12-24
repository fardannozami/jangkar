// Package parser turns the plain text of an Indonesian regulation (the output
// of `pdftotext -layout`) into citable provisions.
//
// Wording is never altered: only whitespace, line breaks and page furniture
// are removed. OCR confusions are undone in article and ayat numbers, which
// become the citation path, but left alone in the text itself.
package parser

import (
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fardannozami/jangkar/internal/domain"
)

const ordinal = `(?i:(?:Pertama|Ke(?:satu|dua|tiga|empat|lima|enam|tujuh|delapan|sembilan|sepuluh|sebelas))(?: Belas| Puluh)?)`

var (
	reBab      = regexp.MustCompile(`^BAB [IVXLCDM]+(?: ?[A-Z])?$`)
	reBagian   = regexp.MustCompile(`^Bagian ` + ordinal + `(?: [A-Z])?(?: [A-Z][a-z].*)?$`)
	reParagraf = regexp.MustCompile(`^Paragraf (?:\d+|` + ordinal + `)(?: ?[A-Z])?$`)
	rePasal    = regexp.MustCompile(`^Pasal (\d+)([A-Z]{0,2})$`)
	reListItem = regexp.MustCompile(`^([a-z]|\d+)[.)]\s`)

	reAyat = regexp.MustCompile(`^\( ?(\d{1,2}) ?([a-z]?)\) ?(.*)$`)
	// OCR variants of an ayat label: "(21 Setiap ..." and "l2l Dalam ...".
	reAyatNoBracket = regexp.MustCompile(`^\((\d{1,2})1 (.*)$`)
	reAyatBars      = regexp.MustCompile(`^[l\[{](\d{1,2})[l\]}] (.*)$`)

	// A line ending like this is mid-reference, so a "Pasal 5" or "(2)" that
	// follows is wrapped text and not a new unit.
	reRefTail = regexp.MustCompile(`(?i)(,|\b(dalam|pada|dan|atau|dan/atau|dengan|pasal|ayat|huruf|angka|ketentuan|dari|oleh|serta|jo\.?|juncto|sampai|bahwa|yang))$`)

	// The body ends where the closing formula, signature, elucidation or
	// attachments begin.
	endOfBody = []*regexp.Regexp{
		regexp.MustCompile(`^P ?E ?N ?J ?E ?L ?A ?S ?A ?N$`),
		regexp.MustCompile(`^Agar setiap orang mengetahui`),
		regexp.MustCompile(`^(Ditetapkan|Disahkan) di `),
		regexp.MustCompile(`^LAMPIRAN\b`),
	}
)

// Document is a parsed regulation.
type Document struct {
	Provisions []domain.Provision
	// Changes lists the articles an amending regulation supersedes. It does not
	// say which regulation they belong to, so it is only meaningful for a text
	// that amends a single one.
	Changes []domain.PasalChange
	// Unclear holds amending instructions whose effect was not understood, such
	// as "BAB V dihapus". Somebody must list the changed articles by hand.
	Unclear []string
}

// Parse returns only the provisions of a regulation, in document order.
func Parse(r io.Reader, regulation string) ([]domain.Provision, error) {
	doc, err := ParseDocument(r, regulation)
	return doc.Provisions, err
}

// ParseDocument reads regulation text. Text before the first BAB or Pasal
// (Menimbang, Mengingat, ...) is skipped.
//
// Path() is unique within the result. If the official text uses one article
// number twice, both texts are kept in a single provision.
func ParseDocument(r io.Reader, regulation string) (Document, error) {
	lines, err := readLines(r)
	if err != nil {
		return Document{}, err
	}
	s := &state{regulation: regulation, index: map[[4]string]int{}}
	for i, l := range lines {
		if matchAny(endOfBody, l.text) && (i == 0 || !reRefTail.MatchString(lines[i-1].text)) {
			break
		}
		s.next = lines[i+1:]
		s.handle(l.text)
		s.prev = l.text
	}
	s.flush()
	s.closeInstruction()
	return s.doc, nil
}

type state struct {
	regulation string
	doc        Document
	index      map[[4]string]int

	prev string // previous content line
	next []line // lines after the current one

	bab, bagian, paragraf string
	title                 *string // heading still collecting its title

	pasal string
	ayat  string
	buf   strings.Builder

	// Inside "Pasal I" of an amending regulation.
	amending    bool
	angka       int
	target      string
	instruction strings.Builder
	instructing bool     // reading the instruction, before the new wording
	expected    []string // articles the instruction names
	used        map[string]bool
	lastTarget  string
}

func (s *state) handle(text string) {
	if m := reAmendPasal.FindStringSubmatch(text); m != nil && !reRefTail.MatchString(s.prev) {
		s.startAmendPasal(m[1])
		return
	}
	if s.opensOmnibus() {
		s.amending, s.instructing, s.angka = true, true, 0
		s.used = map[string]bool{}
	} else if s.amending && s.pasal != "I" && rePasal.MatchString(text) && s.nextOpensAmendment() {
		s.flush()
		s.closeInstruction()
		s.amending, s.angka, s.target = false, 0, ""
	}
	if s.amending {
		if s.startItem(text) || s.startTarget(text) {
			return
		}
	} else if m := rePasal.FindStringSubmatch(text); m != nil && s.isPasalHeading(m[1], m[2]) {
		s.flush()
		s.title = nil
		s.pasal, s.ayat = m[1]+m[2], ""
		return
	}
	if s.startHeading(text) {
		return
	}

	switch {
	case s.title != nil:
		*s.title = join(*s.title, text)
		if s.instructing {
			s.appendText(text)
		}
	case s.pasal == "":
		// Preamble.
	default:
		if label, rest, ok := s.ayatStart(text); ok {
			s.flush()
			s.ayat = label
			s.buf.WriteString(rest)
			return
		}
		s.appendText(text)
	}
}

// opensOmnibus reports whether the current article is an amending one that is
// not called "Pasal I", as in omnibus laws: "Pasal 57 Beberapa ketentuan dalam
// Undang-Undang Nomor 17 Tahun 2008 ... diubah sebagai berikut:".
func (s *state) opensOmnibus() bool {
	return !s.amending && s.pasal != "" && s.ayat == "" && strings.HasSuffix(s.prev, ":") &&
		reAmendIntro.MatchString(s.buf.String())
}

func (s *state) nextOpensAmendment() bool {
	return len(s.next) > 0 && strings.HasPrefix(s.next[0].text, "Beberapa ketentuan dalam ")
}

// startHeading handles BAB, Bagian and Paragraf. A heading must lead to an
// article soon; otherwise the line is content that merely looks like one.
func (s *state) startHeading(text string) bool {
	var field *string
	switch {
	case reBab.MatchString(text):
		field = &s.bab
	case reBagian.MatchString(text):
		field = &s.bagian
	case reParagraf.MatchString(text):
		field = &s.paragraf
	default:
		return false
	}
	if reRefTail.MatchString(s.prev) && s.title == nil {
		return false
	}
	if !s.leadsToPasal() {
		return false
	}

	if s.instructing {
		s.breakLine()
		s.appendText(text)
	} else {
		s.flush()
		s.ayat, s.target = "", ""
		if !s.amending {
			s.pasal = ""
		}
	}
	switch field {
	case &s.bab:
		s.bagian, s.paragraf = "", ""
	case &s.bagian:
		s.paragraf = ""
	}
	*field = text
	s.title = field
	return true
}

func (s *state) leadsToPasal() bool {
	for i, l := range s.next {
		if i == 12 {
			break
		}
		if rePasal.MatchString(l.text) || s.amending && reTarget.MatchString(l.text) {
			return true
		}
	}
	return false
}

func (s *state) isPasalHeading(digits, suffix string) bool {
	if s.title != nil || s.pasal == "" {
		return true
	}
	if reRefTail.MatchString(s.prev) {
		return false
	}
	n, _ := strconv.Atoi(digits)
	last, lastSuffix := splitPasal(s.pasal)
	if n == last+1 && suffix == "" || n == last && suffix > lastSuffix {
		return true
	}
	// Out of sequence: only between two complete sentences.
	return endsSentence(s.prev) && s.nextStartsSentence()
}

func (s *state) nextStartsSentence() bool {
	return len(s.next) > 0 && (strings.HasPrefix(s.next[0].text, "(1") || startsUpper(s.next[0].text))
}

// ayatStart reports whether the line opens a new ayat and returns its label
// and the text after it.
func (s *state) ayatStart(text string) (label, rest string, ok bool) {
	last, lastSuffix := splitPasal(s.ayat)
	digits, suffix := "", ""
	if m := reAyat.FindStringSubmatch(text); m != nil {
		digits, suffix, rest = m[1], m[2], m[3]
	} else {
		m := reAyatNoBracket.FindStringSubmatch(text)
		if m == nil {
			m = reAyatBars.FindStringSubmatch(text)
		}
		// Damaged labels are trusted only when they fit the sequence.
		if m == nil || m[1] != strconv.Itoa(last+1) {
			return "", "", false
		}
		digits, rest = m[1], m[2]
	}
	if s.buf.Len() > 0 && reRefTail.MatchString(s.prev) {
		return "", "", false
	}

	n, _ := strconv.Atoi(digits)
	label = strconv.Itoa(n) + suffix
	expected := n == last+1 && suffix == "" || n == last && suffix > lastSuffix
	boundary := s.buf.Len() == 0 || endsSentence(s.prev)
	upper := rest == "" || startsUpper(rest)
	switch {
	case expected:
		return label, rest, boundary || upper
	case n > last:
		return label, rest, boundary && upper
	}
	return "", "", false
}

// startAmendPasal opens "Pasal I" (the list of changes) or a closing article.
func (s *state) startAmendPasal(roman string) {
	s.flush()
	s.closeInstruction()
	s.title = nil
	s.pasal, s.ayat, s.target, s.angka = roman, "", "", 0
	s.bab, s.bagian, s.paragraf = "", "", ""
	s.amending = roman == "I"
	s.instructing = s.amending
	s.used = map[string]bool{}
}

func (s *state) startItem(text string) bool {
	m := reItem.FindStringSubmatchIndex(text)
	if m == nil {
		return false
	}
	n, err := strconv.Atoi(canonical(text[m[2]:m[3]]))
	if err != nil || n <= s.angka || n != s.angka+1 && !endsSentence(s.prev) {
		return false
	}
	// A quoted article can hold a numbered list too, so the sentence must
	// really order a change.
	body := text[m[4]:]
	sentence := body
	for i := 0; i < len(s.next) && i < 10 && !endsSentence(sentence); i++ {
		sentence = join(sentence, s.next[i].text)
	}
	if !reVerb.MatchString(sentence) {
		return false
	}

	s.flush()
	s.closeInstruction()
	s.instruction.Reset()
	s.title = nil
	s.angka, s.target, s.lastTarget, s.ayat = n, "", "", ""
	s.bab, s.bagian, s.paragraf = "", "", ""
	s.instructing = true
	s.expected = pasalRefs(sentence)
	s.used = map[string]bool{}
	s.buf.WriteString(body)
	return true
}

// startTarget recognises the heading of a rewritten or inserted article.
func (s *state) startTarget(text string) bool {
	m := reTarget.FindStringSubmatch(text)
	if m == nil || s.title == nil && reRefTail.MatchString(s.prev) {
		return false
	}
	id := fixB(canonical(m[1]), s.lastTarget)
	if s.used[id] {
		return false
	}
	named := false
	for _, e := range s.expected {
		named = named || e == id
	}
	if !named && !endsSentence(s.prev) && s.title == nil {
		return false
	}
	s.flush()
	s.closeInstruction()
	s.title = nil
	s.target, s.lastTarget, s.ayat = id, id, ""
	s.used[id] = true
	return true
}

func (s *state) closeInstruction() {
	if !s.instructing {
		return
	}
	s.instructing = false
	text := strings.TrimSpace(s.instruction.String())
	changes := parseChanges(text)
	s.doc.Changes = append(s.doc.Changes, changes...)
	if len(changes) == 0 && text != "" && !reHarmless.MatchString(text) && !(s.angka == 0 && reIntro.MatchString(text)) {
		s.doc.Unclear = append(s.doc.Unclear, text)
	}
	s.instruction.Reset()
}

// appendText keeps list items (a., b., 1., 2.) on their own lines and joins
// everything else, since PDF extraction wraps sentences mid-way.
func (s *state) appendText(text string) {
	if s.buf.Len() > 0 && reListItem.MatchString(text) {
		s.breakLine()
	}
	cur := s.buf.String()
	if cur != "" && !strings.HasSuffix(cur, "\n") && !joinsHyphen(cur, text) {
		s.buf.WriteByte(' ')
	}
	s.buf.WriteString(text)
}

func (s *state) breakLine() {
	if s.buf.Len() > 0 {
		s.buf.WriteByte('\n')
	}
}

func (s *state) flush() {
	text := strings.TrimSpace(s.buf.String())
	s.buf.Reset()
	if s.pasal == "" || text == "" {
		return
	}
	if s.instructing {
		s.instruction.WriteString(strings.ReplaceAll(text, "\n", " "))
	}
	p := domain.Provision{
		Regulation:  s.regulation,
		Bab:         s.bab,
		Bagian:      s.bagian,
		Paragraf:    s.paragraf,
		Pasal:       s.pasal,
		TargetPasal: s.target,
		Ayat:        s.ayat,
		Text:        text,
	}
	if s.angka > 0 {
		p.Angka = strconv.Itoa(s.angka)
	}
	key := [4]string{p.Pasal, p.Angka, p.TargetPasal, p.Ayat}
	if i, ok := s.index[key]; ok {
		s.doc.Provisions[i].Text += "\n" + text
		return
	}
	s.index[key] = len(s.doc.Provisions)
	s.doc.Provisions = append(s.doc.Provisions, p)
}

func splitPasal(s string) (int, string) {
	digits := strings.TrimRightFunc(s, unicode.IsLetter)
	n, _ := strconv.Atoi(digits)
	return n, s[len(digits):]
}

func endsSentence(s string) bool {
	return s == "" || strings.ContainsAny(s[len(s)-1:], ".;:")
}

func startsUpper(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(r)
}

func join(a, b string) string {
	if joinsHyphen(a, b) {
		return a + b
	}
	return a + " " + b
}

// joinsHyphen reports whether a word was wrapped at its hyphen, as in
// "perundang-/undangan". "intra- dan antarmoda" keeps its space.
func joinsHyphen(a, b string) bool {
	if !strings.HasSuffix(a, "-") || len(a) < 2 {
		return false
	}
	before, _ := utf8.DecodeLastRuneInString(a[:len(a)-1])
	after, _ := utf8.DecodeRuneInString(b)
	if !unicode.IsLetter(before) || !unicode.IsLetter(after) {
		return false
	}
	switch strings.Fields(b)[0] {
	case "dan", "atau", "dan/atau", "maupun", "serta":
		return false
	}
	return true
}
