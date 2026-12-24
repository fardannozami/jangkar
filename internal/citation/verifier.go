// Package citation checks an LLM answer against the provisions that were
// actually retrieved for it. The check is deterministic on purpose: a model
// must not be the judge of whether a model quoted the law correctly.
package citation

import (
	"fmt"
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
	// UngroundedNegation: the answer denies a duty, but no source has an exception.
	UngroundedNegation ProblemKind = "ungrounded_negation"
	// UngroundedDuty and UngroundedPermission: the answer says "wajib", "boleh" or
	// "tanpa" while no quote says anything of the kind.
	UngroundedDuty       ProblemKind = "ungrounded_duty"
	UngroundedPermission ProblemKind = "ungrounded_permission"
	// UngroundedLink: the answer sends the reader somewhere the law does not.
	UngroundedLink ProblemKind = "ungrounded_link"
	// UngroundedTerm: the answer uses an abbreviation its sources know nothing about.
	UngroundedTerm ProblemKind = "ungrounded_term"
	// CutNegation: the quote starts right after a "tidak" or "dilarang".
	CutNegation ProblemKind = "cut_negation"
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

// VerifyQuestion is Verify, but the answer may also repeat the size of the ship
// in the question ("kapal 30 GT").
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

	var sources, quotes []string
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
		case cutsNegation(text, quote):
			add(CutNegation, c, "")
		case len(strings.Fields(quote)) < minQuoteWords && quote != text:
			add(QuoteTooShort, c, "")
		default:
			sources = append(sources, p.Regulation, p.Path(), p.Text)
			quotes = append(quotes, quote)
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
	res.Problems = grounding(normalize(question), normalize(a.Text), evidence, strings.Join(quotes, " \n "))
	res.Problems = append(res.Problems, ungroundedTerms(a.Text, evidence)...)
	return res
}

// containsWords reports whether sub occurs in s without cutting a word or
// number in half: "5 meter" must not match inside "15 meter".
func containsWords(s, sub string) bool { return len(occurrences(s, sub)) > 0 }

// cutsNegation reports whether every occurrence of quote directly follows a
// negation, which turns the meaning around.
func cutsNegation(text, quote string) bool {
	for _, at := range occurrences(text, quote) {
		if !reNegatedEnd.MatchString(text[:at]) {
			return false
		}
	}
	return true
}

// occurrences returns where sub occurs in s as whole words and numbers.
func occurrences(s, sub string) []int {
	if sub == "" {
		return nil
	}
	var out []int
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], sub)
		if i < 0 {
			break
		}
		start := from + i
		if !splitsToken(s, start) && !splitsToken(s, start+len(sub)) {
			out = append(out, start)
		}
		_, size := utf8.DecodeRuneInString(s[start:])
		from = start + size
	}
	return out
}

// splitsToken reports whether position i is inside a word or a number, counting
// "2,5" and "300.000.000" as one number.
func splitsToken(s string, i int) bool {
	before, n := utf8.DecodeLastRuneInString(s[:i])
	after, m := utf8.DecodeRuneInString(s[i:])
	if isWord(before) && isWord(after) {
		return true
	}
	sep := func(r rune) bool { return r == '.' || r == ',' }
	if sep(after) && unicode.IsDigit(before) {
		next, _ := utf8.DecodeRuneInString(s[i+m:])
		return unicode.IsDigit(next)
	}
	if sep(before) && unicode.IsDigit(after) {
		prev, _ := utf8.DecodeLastRuneInString(s[:i-n])
		return unicode.IsDigit(prev)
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
