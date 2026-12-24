// Package citation checks an LLM answer against the provisions that were
// actually retrieved for it. The check is deterministic on purpose: a model
// must not be the judge of whether a model quoted the law correctly.
package citation

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fardannozami/jangkar/internal/domain"
)

// Citation is one claim's source as the model reports it.
type Citation struct {
	Regulation string `json:"regulation"`
	Path       string `json:"path"`  // "Pasal 12 ayat (3)"
	Quote      string `json:"quote"` // verbatim excerpt of the provision text
}

// Answer is the structured output the model is asked to produce.
type Answer struct {
	Refused   bool       `json:"refused"`
	Citations []Citation `json:"citations"` // before Text: the model quotes first, then answers
	Text      string     `json:"text"`
}

type ProblemKind string

const (
	NoCitations   ProblemKind = "no_citations"
	EmptyQuote    ProblemKind = "empty_quote"
	NotRetrieved  ProblemKind = "not_retrieved"
	QuoteMismatch ProblemKind = "quote_mismatch"
	// QuoteTooShort: a word or two match almost any provision and prove nothing.
	QuoteTooShort ProblemKind = "quote_too_short"
	EmptyText     ProblemKind = "empty_text"
	// UngroundedNumber: the answer states a figure its sources do not contain.
	UngroundedNumber ProblemKind = "ungrounded_number"
	// UngroundedPasal: the answer names an article that is not among its sources.
	UngroundedPasal ProblemKind = "ungrounded_pasal"
)

type Problem struct {
	Kind     ProblemKind
	Citation Citation
	Detail   string // the offending figure or article in the answer text
}

func (p Problem) String() string {
	if p.Detail != "" {
		return fmt.Sprintf("%s: %s", p.Kind, p.Detail)
	}
	return fmt.Sprintf("%s: %s %s", p.Kind, p.Citation.Regulation, p.Citation.Path)
}

type Result struct {
	Problems []Problem
}

func (r Result) Valid() bool { return len(r.Problems) == 0 }

// minQuoteWords applies unless the quote is the whole provision.
const minQuoteWords = 3

// Verify accepts a refusal as is. Otherwise every citation must point to a
// retrieved provision and quote it verbatim (ignoring case and whitespace),
// and figures and articles in the answer text must come from those sources.
func Verify(a Answer, retrieved []domain.Provision) Result {
	return VerifyQuestion("", a, retrieved)
}

// VerifyQuestion is Verify, but the answer may also repeat figures and articles
// that appear in the question ("kapal 30 GT").
func VerifyQuestion(question string, a Answer, retrieved []domain.Provision) Result {
	var res Result
	if a.Refused {
		return res
	}
	add := func(kind ProblemKind, c Citation, detail string) {
		res.Problems = append(res.Problems, Problem{Kind: kind, Citation: c, Detail: detail})
	}
	if len(a.Citations) == 0 {
		add(NoCitations, Citation{}, "")
		return res
	}

	byKey := make(map[string]domain.Provision, len(retrieved))
	for _, p := range retrieved {
		byKey[key(p.Regulation, p.Path())] = p
	}

	sources := []string{question}
	for _, c := range a.Citations {
		p, ok := byKey[key(c.Regulation, c.Path)]
		text, quote := normalize(p.Text), normalize(c.Quote)
		switch {
		case !ok:
			add(NotRetrieved, c, "")
		case quote == "":
			add(EmptyQuote, c, "")
		case !containsWords(text, quote):
			add(QuoteMismatch, c, "")
		case len(strings.Fields(quote)) < minQuoteWords && quote != text:
			add(QuoteTooShort, c, "")
		default:
			sources = append(sources, p.Regulation, p.Path(), p.Text)
		}
	}

	if normalize(a.Text) == "" {
		add(EmptyText, Citation{}, "")
	}
	// Bad citations already explain missing sources; do not report twice.
	if len(res.Problems) > 0 {
		return res
	}
	evidence := normalize(strings.Join(sources, " \n "))
	known := map[string]bool{}
	for _, n := range reNumber.FindAllString(evidence, -1) {
		known[n] = true
	}
	for _, n := range reNumber.FindAllString(a.Text, -1) {
		if !known[n] {
			add(UngroundedNumber, Citation{}, n)
		}
	}
	for _, ref := range rePasal.FindAllString(normalize(a.Text), -1) {
		if !containsWords(evidence, ref) {
			add(UngroundedPasal, Citation{}, ref)
		}
	}
	return res
}

var (
	reNumber = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
	rePasal  = regexp.MustCompile(`\bpasal \d+[a-z]?\b`)
)

// containsWords reports whether sub occurs in s without cutting a word or
// number in half: "5 meter" must not match inside "15 meter".
func containsWords(s, sub string) bool {
	for from := 0; from <= len(s); {
		i := strings.Index(s[from:], sub)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(sub)
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		first, size := utf8.DecodeRuneInString(sub)
		last, _ := utf8.DecodeLastRuneInString(sub)
		if !(isWord(before) && isWord(first)) && !(isWord(last) && isWord(after)) {
			return true
		}
		from = start + size
	}
	return false
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func key(regulation, path string) string {
	return normalize(regulation) + "|" + normalize(path)
}

func normalize(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// SameSource reports whether c cites p.
func SameSource(c Citation, p domain.Provision) bool {
	return key(c.Regulation, c.Path) == key(p.Regulation, p.Path())
}
