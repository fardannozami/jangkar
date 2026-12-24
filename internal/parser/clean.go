package parser

import (
	"bufio"
	"io"
	"regexp"
	"strings"
	"unicode"
)

// line is one non-blank line of content with its whitespace collapsed.
type line struct {
	text   string
	indent int
}

var (
	// Page furniture that is safe to drop anywhere in the document.
	noise = []*regexp.Regexp{
		regexp.MustCompile(`^-\s*\d+\s*-$`),
		regexp.MustCompile(`^(PRESIDEN|MENTERI PERHUBUNGAN)\s+REPUBLIK INDONESIA$`),
		regexp.MustCompile(`(?i)^(www\.)?(peraturan\.go\.id|jdih\.\S+)$`),
		regexp.MustCompile(`^\d{4}, No\. ?\d+( ?-\d+-)?$`), // Berita Negara running head
		regexp.MustCompile(`^\S.{0,40}\s\. \. \.$`),        // catchword: "ayat . . ."
	}

	// Furniture recognised only in the margin of a page.
	rePageNumber = regexp.MustCompile(`^([-_] ?[\dlLIoOrt]{1,3} ?[-_]?|[\dlLIoOrt]{1,3} ?[-_])$`)
	reLetterhead = regexp.MustCompile(`^([PF]RES\S?DE[NH]|\S?[RH]E\S+ I\S+)$`)
	reFooter     = regexp.MustCompile(`(?i)^(SK No ?[\dlIOL]{4,} ?[A-Z\d]?|(www\.)?peraturan\.go\.id)$`)
	reDots       = regexp.MustCompile(`(\. ?){2,}$|…$`)
	reStructural = regexp.MustCompile(`(?i)^(BAB|Bagian|Paragraf|Pasal)\b`)
)

// readLines splits the text into pages (pdftotext separates them with a form
// feed), removes headers, footers and catchwords, and returns what is left.
func readLines(r io.Reader) ([]line, error) {
	pages := [][]line{nil}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		for i, part := range strings.Split(sc.Text(), "\f") {
			if i > 0 {
				pages = append(pages, nil)
			}
			text := strings.Join(strings.Fields(part), " ")
			if text == "" {
				continue
			}
			indent := len(part) - len(strings.TrimLeft(part, " \t"))
			last := len(pages) - 1
			pages[last] = append(pages[last], line{text, indent})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}

	if len(pages) > 1 {
		for i := range pages {
			pages[i] = trimMargins(pages[i])
		}
		for i := range pages[:len(pages)-1] {
			pages[i] = trimCatchword(pages[i], firstLine(pages[i+1:]))
		}
	}

	var out []line
	for _, page := range pages {
		for _, l := range page {
			if !matchAny(noise, l.text) {
				out = append(out, l)
			}
		}
	}
	return out, nil
}

func trimMargins(p []line) []line {
	// Everything above a page number is letterhead, if it looks like it.
	for i := 0; i < len(p) && i < 4; i++ {
		if rePageNumber.MatchString(p[i].text) {
			p = p[i+1:]
			break
		}
		if !isLetterhead(p[i].text) {
			break
		}
	}
	for len(p) > 0 && (reLetterhead.MatchString(p[0].text) || matchAny(noise[:4], p[0].text)) {
		p = p[1:]
	}
	for len(p) > 0 && (reFooter.MatchString(p[len(p)-1].text) || matchAny(noise[:4], p[len(p)-1].text)) {
		p = p[:len(p)-1]
	}
	return p
}

func isLetterhead(s string) bool {
	if matchAny(noise[:4], s) {
		return true
	}
	if reStructural.MatchString(s) || len(strings.Fields(s)) > 4 {
		return false
	}
	upper, letters := 0, 0
	for _, r := range s {
		switch {
		case unicode.IsUpper(r):
			upper++
			letters++
		case unicode.IsLetter(r):
			letters++
		case r != ' ' && r != '|':
			return false
		}
	}
	return letters > 0 && upper*2 >= letters
}

// trimCatchword drops the preview of the next page's first words that older
// official layouts print at the bottom right of a page.
func trimCatchword(p []line, next string) []line {
	if len(p) == 0 {
		return p
	}
	last := p[len(p)-1]
	if len(strings.Fields(last.text)) > 6 {
		return p
	}
	word := squash(last.text)
	isPreview := last.indent >= 25 && word != "" && next != "" && strings.HasPrefix(squash(next), word)
	if isPreview || reDots.MatchString(last.text) {
		return p[:len(p)-1]
	}
	return p
}

func firstLine(pages [][]line) string {
	for _, p := range pages {
		if len(p) > 0 {
			return p[0].text
		}
	}
	return ""
}

// squash keeps letters and digits only and folds the glyphs OCR confuses, so
// "L7. Pelabuhan. . ." compares equal to the start of "17. Pelabuhan Utama".
func squash(s string) string {
	if m := reAyatNoBracket.FindStringSubmatch(s); m != nil {
		s = m[1] + m[2]
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 'l' || r == 'I' || r == 'L' || r == 'i':
			b.WriteByte('1')
		case r == 'o' || r == 'O':
			b.WriteByte('0')
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func matchAny(res []*regexp.Regexp, s string) bool {
	for _, re := range res {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}
