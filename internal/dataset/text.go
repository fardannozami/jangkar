package dataset

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/fardannozami/jangkar/internal/domain"
)

// normalize lowercases and keeps only letters and digits, separated by spaces.
func normalize(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// regKey makes "PM Nomor 1 Tahun 2020" and "PM 1 Tahun 2020" equal.
func regKey(s string) string {
	if id, err := domain.ParseRegulationID(s); err == nil {
		s = id.String()
	}
	return normalize(s)
}

func provisionKey(p domain.Provision) string {
	return regKey(p.Regulation) + "|" + strings.ToLower(p.Path())
}

var stopwords = set(`yang dan atau di ke dari dengan untuk pada dalam oleh adalah ini itu apa saja apakah siapa
	berapa bagaimana kapan mana kepada bagi mengenai tentang setiap sebagai secara akan telah tidak dapat lebih
	paling serta antara lain hal menurut berdasarkan boleh bolehkah harus wajib dilarang dilakukan melakukan
	sebutkan jelaskan dimaksud definisi pengertian`)

func contentWords(normalized string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(normalized) {
		if !stopwords[w] {
			m[w] = true
		}
	}
	return m
}

func overlap(a, b map[string]bool) int {
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return n
}

var reRegSuffix = regexp.MustCompile(`(?: (?:menurut|dalam|berdasarkan|di))? \pL+ (?:nomor )?\d+ tahun \d{4}`)

// questionSet recognises repeated and reworded questions.
type questionSet struct {
	exact  map[string]bool
	golden []map[string]bool
}

func newQuestionSet(golden []string) *questionSet {
	s := &questionSet{exact: map[string]bool{}}
	for _, q := range golden {
		n := bareQuestion(q)
		s.exact[n] = true
		if w := contentWords(n); len(w) > 0 {
			s.golden = append(s.golden, w)
		}
	}
	return s
}

// bareQuestion ignores which regulation is named.
func bareQuestion(q string) string {
	return strings.TrimSpace(reRegSuffix.ReplaceAllString(" "+normalize(q), ""))
}

// add reports whether q is new: not asked before, and not close to a golden
// question. Closeness is the Jaccard similarity of the content words.
func (s *questionSet) add(q string) bool {
	n := bareQuestion(q)
	if s.exact[n] {
		return false
	}
	words := contentWords(n)
	for _, g := range s.golden {
		common := overlap(words, g)
		if union := len(words) + len(g) - common; float64(common) >= 0.75*float64(union) {
			return false
		}
	}
	s.exact[n] = true
	return true
}
