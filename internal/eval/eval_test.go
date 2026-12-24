package eval

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/fardannozami/jangkar/internal/answer"
	"github.com/fardannozami/jangkar/internal/domain"
)

func TestLoadCasesRejects(t *testing.T) {
	for _, in := range []string{
		"",
		`{"id":"a","question":"q","expected":[],"must_refuse":false}`,
		`{"id":"a","question":"q","expected":[{"regulation":"r","path":"p"}],"must_refuse":true}`,
		`{"id":"a","must_refuse":true}` + "\n" + `{"id":"a","must_refuse":true}`,
	} {
		if _, err := LoadCases(strings.NewReader(in)); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

type tracer map[string]answer.Trace

func (tr tracer) Trace(_ context.Context, q string) (answer.Trace, error) {
	t, ok := tr[q]
	if !ok {
		return t, errors.New("down")
	}
	return t, nil
}

func TestMetrics(t *testing.T) {
	p := domain.Provision{Regulation: "R", Pasal: "1"}
	right := []Source{{"R", "Pasal 1"}}
	cands := []domain.Candidate{{Provision: p}}
	refusal := answer.Response{Refused: true}
	answered := func(path string) answer.Response {
		return answer.Response{Citations: []answer.CitedProvision{{Regulation: "R", Path: path}}}
	}
	cases := []Case{
		{ID: "right", Question: "right", Expected: right},
		{ID: "wrong citation", Question: "wrong", Expected: right},
		{ID: "refused", Question: "refused", Expected: right},
		{ID: "error", Question: "error", Expected: right},
		{ID: "good refusal", Question: "refused", MustRefuse: true},
		{ID: "bad answer", Question: "right", MustRefuse: true},
		{ID: "error is not a refusal", Question: "error", MustRefuse: true},
	}
	rep, err := Run(context.Background(), cases, nil, tracer{
		"right":   {Retrieved: cands, Response: answered("Pasal 1")},
		"wrong":   {Retrieved: cands, Response: answered("Pasal 2")},
		"refused": {Response: refusal},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.RecallAtK != 0.5 || rep.AnswerRate != 0.5 || rep.CitationAccuracy != 0.5 || rep.CitationPrecision != 0.5 || rep.Errors != 2 {
		t.Errorf("report %+v", rep)
	}
	if rep.RefusalAccuracy < 0.33 || rep.RefusalAccuracy > 0.34 {
		t.Errorf("refusal accuracy %v", rep.RefusalAccuracy)
	}
}
