// Package parser turns the plain text of an Indonesian regulation (for
// example the output of `pdftotext -layout`) into citable provisions.
//
// Known limitation: amendment regulations that wrap changed articles inside
// "Pasal I" / "Pasal II" are not handled yet; the quoted inner articles are
// parsed as if they belonged to the amending regulation.
package parser

import (
	"bufio"
	"io"
	"regexp"
	"strings"

	"github.com/fardannozami/jangkar/internal/domain"
)

var (
	reBab      = regexp.MustCompile(`^BAB\s+([IVXLCDM]+)$`)
	reBagian   = regexp.MustCompile(`^Bagian\s+\S+$`)
	reParagraf = regexp.MustCompile(`^Paragraf\s+\d+$`)
	rePasal    = regexp.MustCompile(`^Pasal\s+(\d+[A-Z]?)$`)
	reAyat     = regexp.MustCompile(`^\((\d+[a-z]?)\)\s*(.*)$`)
	reListItem = regexp.MustCompile(`^([a-z]|\d+)\.\s`)

	// Lines repeated on every PDF page that are not part of the content.
	noise = []*regexp.Regexp{
		regexp.MustCompile(`^-\s*\d+\s*-$`),
		regexp.MustCompile(`^(PRESIDEN|MENTERI PERHUBUNGAN)\s+REPUBLIK INDONESIA$`),
		regexp.MustCompile(`(?i)^(www\.)?(peraturan\.go\.id|jdih\.\S+)$`),
	}

	// The body ends where the closing formula or the elucidation begins.
	endOfBody = []*regexp.Regexp{
		regexp.MustCompile(`^PENJELASAN$`),
		regexp.MustCompile(`^Agar setiap orang mengetahuinya`),
	}
)

type state struct {
	regulation string
	out        []domain.Provision

	bab, bagian, paragraf string
	pendingTitle          *string // heading whose title is on the next line

	pasal string
	ayat  string
	buf   strings.Builder
}

// Parse reads regulation text and returns its provisions in document order.
// Text before the first BAB or Pasal (Menimbang, Mengingat, ...) is skipped.
func Parse(r io.Reader, regulation string) ([]domain.Provision, error) {
	s := &state{regulation: regulation}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || matchAny(noise, line) {
			continue
		}
		if matchAny(endOfBody, line) {
			break
		}
		s.handle(line)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	s.flush()
	return s.out, nil
}

func (s *state) handle(line string) {
	if s.pendingTitle != nil {
		*s.pendingTitle += " " + line
		s.pendingTitle = nil
		return
	}

	switch {
	case reBab.MatchString(line):
		s.flush()
		s.pasal = ""
		s.bab, s.bagian, s.paragraf = line, "", ""
		s.pendingTitle = &s.bab
	case reBagian.MatchString(line):
		s.flush()
		s.pasal = ""
		s.bagian, s.paragraf = line, ""
		s.pendingTitle = &s.bagian
	case reParagraf.MatchString(line):
		s.flush()
		s.pasal = ""
		s.paragraf = line
		s.pendingTitle = &s.paragraf
	case rePasal.MatchString(line):
		s.flush()
		s.pasal = rePasal.FindStringSubmatch(line)[1]
		s.ayat = ""
	case s.pasal == "":
		// Preamble or heading noise outside any pasal.
	case reAyat.MatchString(line):
		s.flush()
		m := reAyat.FindStringSubmatch(line)
		s.ayat = m[1]
		s.buf.WriteString(m[2])
	default:
		s.appendText(line)
	}
}

// appendText keeps list items (a., b., 1., 2.) on their own lines and joins
// everything else, since PDF extraction wraps sentences mid-way.
func (s *state) appendText(line string) {
	if s.buf.Len() > 0 {
		if reListItem.MatchString(line) {
			s.buf.WriteByte('\n')
		} else {
			s.buf.WriteByte(' ')
		}
	}
	s.buf.WriteString(line)
}

func (s *state) flush() {
	text := strings.TrimSpace(s.buf.String())
	s.buf.Reset()
	if s.pasal == "" || text == "" {
		return
	}
	s.out = append(s.out, domain.Provision{
		Regulation: s.regulation,
		Bab:        s.bab,
		Bagian:     s.bagian,
		Paragraf:   s.paragraf,
		Pasal:      s.pasal,
		Ayat:       s.ayat,
		Text:       text,
	})
}

func matchAny(res []*regexp.Regexp, line string) bool {
	for _, re := range res {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}
