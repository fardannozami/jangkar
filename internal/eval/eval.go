// Package eval measures the pipeline against a golden set.
package eval

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/fardannozami/jangkar/internal/answer"
	"github.com/fardannozami/jangkar/internal/domain"
)

type Source struct {
	Regulation string `json:"regulation"`
	Path       string `json:"path"`
}

// Case is one line of eval/golden.jsonl. Expected lists every provision that
// answers the question on its own.
type Case struct {
	ID         string   `json:"id"`
	Question   string   `json:"question"`
	Expected   []Source `json:"expected"`
	MustRefuse bool     `json:"must_refuse"`
}

func LoadCases(r io.Reader) ([]Case, error) {
	var out []Case
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	for line := 1; sc.Scan(); line++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var c Case
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		if c.ID == "" || seen[c.ID] {
			return nil, fmt.Errorf("line %d: missing or duplicate id %q", line, c.ID)
		}
		if c.MustRefuse == (len(c.Expected) > 0) {
			return nil, fmt.Errorf("line %d: %s must either refuse or have expected sources", line, c.ID)
		}
		seen[c.ID] = true
		out = append(out, c)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("golden set is empty")
	}
	return out, nil
}

// Outcome is the result for one case.
type Outcome struct {
	Case      Case     `json:"case"`
	Retrieved []Source `json:"retrieved"`
	TopScore  float64  `json:"top_score"`
	Hit       bool     `json:"hit"` // an expected provision was retrieved

	// Only with a model.
	Refused   bool     `json:"refused"`
	Reason    string   `json:"reason,omitempty"`
	Text      string   `json:"text,omitempty"`
	Cited     []Source `json:"cited,omitempty"`
	CitedHit  bool     `json:"cited_hit"`  // an expected provision was cited
	CitedGood int      `json:"cited_good"` // number of expected provisions among Cited
	LatencyMS int64    `json:"latency_ms,omitempty"`
	Err       string   `json:"error,omitempty"`
}

// Report scores sources and refusals with rates from 0 to 1; nothing here judges
// whether the answer text is right. A case that failed with an error counts as
// wrong in every metric.
type Report struct {
	Cases      int     `json:"cases"`
	Answerable int     `json:"answerable"`
	Errors     int     `json:"errors"`
	RecallAtK  float64 `json:"recall_at_k"` // answerable cases with an expected provision retrieved

	CitationAccuracy float64 `json:"citation_accuracy"` // answered answerable cases that cite an expected provision
	// CitationPrecision is the share of all citations in answerable cases that
	// are expected. Extra sources lower it even when a right one is cited.
	CitationPrecision float64 `json:"citation_precision"`
	AnswerRate        float64 `json:"answer_rate"`      // answerable cases that were answered
	RefusalAccuracy   float64 `json:"refusal_accuracy"` // must-refuse cases that were refused

	Outcomes []Outcome `json:"outcomes"`
}

type Tracer interface {
	Trace(ctx context.Context, question string) (answer.Trace, error)
}

// Run evaluates the full pipeline, or only retrieval when tracer is nil.
func Run(ctx context.Context, cases []Case, retriever answer.Retriever, tracer Tracer, progress func(Outcome)) (Report, error) {
	var rep Report
	for _, c := range cases {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		o := Outcome{Case: c}
		var cands []domain.Candidate
		var err error
		if tracer == nil {
			cands, err = retriever.Retrieve(ctx, c.Question)
			o.Refused = len(cands) == 0
		} else {
			var t answer.Trace
			t, err = tracer.Trace(ctx, c.Question)
			cands = t.Retrieved
			o.Refused, o.Reason, o.Text = t.Response.Refused, t.Response.RefusalReason, t.Response.Text
			o.LatencyMS = t.Response.LatencyMS
			for _, ct := range t.Response.Citations {
				s := Source{ct.Regulation, ct.Path}
				o.Cited = append(o.Cited, s)
				if contains(c.Expected, s) {
					o.CitedHit = true
					o.CitedGood++
				}
			}
		}
		if err != nil {
			o.Err = err.Error()
		}
		for i, cand := range cands {
			if i == 0 {
				o.TopScore = cand.Score
			}
			s := Source{cand.Provision.Regulation, cand.Provision.Path()}
			o.Retrieved = append(o.Retrieved, s)
			o.Hit = o.Hit || contains(c.Expected, s)
		}
		rep.Outcomes = append(rep.Outcomes, o)
		if progress != nil {
			progress(o)
		}
	}
	rep.summarise()
	return rep, nil
}

func (r *Report) summarise() {
	var hits, answered, citedHits, citations, goodCitations, refusals, refused int
	for _, o := range r.Outcomes {
		r.Cases++
		if o.Err != "" {
			r.Errors++
		}
		if o.Case.MustRefuse {
			refusals++
			if o.Err == "" && o.Refused {
				refused++
			}
			continue
		}
		r.Answerable++
		if o.Err != "" {
			continue
		}
		if o.Hit {
			hits++
		}
		if !o.Refused {
			answered++
			citations += len(o.Cited)
			goodCitations += o.CitedGood
			if o.CitedHit {
				citedHits++
			}
		}
	}
	r.RecallAtK = rate(hits, r.Answerable)
	r.AnswerRate = rate(answered, r.Answerable)
	r.CitationAccuracy = rate(citedHits, answered)
	r.CitationPrecision = rate(goodCitations, citations)
	r.RefusalAccuracy = rate(refused, refusals)
}

func rate(n, of int) float64 {
	if of == 0 {
		return 0
	}
	return float64(n) / float64(of)
}

func contains(list []Source, s Source) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
