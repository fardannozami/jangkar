// Package citation checks an LLM answer against the provisions that were
// actually retrieved for it. The check is deterministic on purpose: a model
// must not be the judge of whether a model quoted the law correctly.
package citation

import (
	"fmt"
	"strings"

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
)

type Problem struct {
	Kind     ProblemKind
	Citation Citation
}

func (p Problem) String() string {
	return fmt.Sprintf("%s: %s %s", p.Kind, p.Citation.Regulation, p.Citation.Path)
}

type Result struct {
	Problems []Problem
}

func (r Result) Valid() bool { return len(r.Problems) == 0 }

// Verify accepts a refusal as is. Otherwise every citation must point to a
// retrieved provision, and its quote must appear verbatim in that provision
// (ignoring case and whitespace differences).
func Verify(a Answer, retrieved []domain.Provision) Result {
	var res Result
	if a.Refused {
		return res
	}
	if len(a.Citations) == 0 {
		res.Problems = append(res.Problems, Problem{Kind: NoCitations})
		return res
	}

	byKey := make(map[string]domain.Provision, len(retrieved))
	for _, p := range retrieved {
		byKey[key(p.Regulation, p.Path())] = p
	}

	for _, c := range a.Citations {
		p, ok := byKey[key(c.Regulation, c.Path)]
		switch {
		case !ok:
			res.Problems = append(res.Problems, Problem{NotRetrieved, c})
		case normalize(c.Quote) == "":
			res.Problems = append(res.Problems, Problem{EmptyQuote, c})
		case !strings.Contains(normalize(p.Text), normalize(c.Quote)):
			res.Problems = append(res.Problems, Problem{QuoteMismatch, c})
		}
	}
	return res
}

func key(regulation, path string) string {
	return normalize(regulation) + "|" + normalize(path)
}

func normalize(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
