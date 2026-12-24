package answer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/llm"
)

type fakeRetriever struct {
	cands []domain.Candidate
	err   error
}

func (f fakeRetriever) Retrieve(context.Context, string) ([]domain.Candidate, error) {
	return f.cands, f.err
}

type fakeModel struct {
	replies []string
	err     error
	calls   [][]llm.Message
	schema  json.RawMessage
}

func (f *fakeModel) Chat(_ context.Context, msgs []llm.Message, schema json.RawMessage) (string, error) {
	f.calls = append(f.calls, msgs)
	f.schema = schema
	if f.err != nil {
		return "", f.err
	}
	return f.replies[min(len(f.calls), len(f.replies))-1], nil
}

var baju = domain.Candidate{
	ID: 7,
	Provision: domain.Provision{Regulation: "PM 99 Tahun 2099", Pasal: "2", Ayat: "1",
		Text: "Setiap kapal wajib membawa baju penolong."},
	Meta:      domain.Regulation{Judul: "Judul", Status: "diubah", URLSumber: "https://x.go.id"},
	AmendedBy: []domain.Relation{{Regulation: "PM 1 Tahun 2100", Tipe: domain.Mengubah}},
}

const (
	good = `{"refused":false,"citations":[{"regulation":"PM 99 Tahun 2099","path":"Pasal 2 ayat (1)","quote":"wajib membawa baju penolong"}],"text":"Ya, wajib."}`
	bad  = `{"refused":false,"citations":[{"regulation":"PM 99 Tahun 2099","path":"Pasal 2 ayat (1)","quote":"harus punya jaket pelampung"}],"text":"Ya, wajib."}`
)

func ask(t *testing.T, m *fakeModel, cands ...domain.Candidate) Response {
	t.Helper()
	r, err := NewService(fakeRetriever{cands: cands}, m, "m", nil).Ask(context.Background(), "Apakah wajib baju penolong?")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestVerifiedAnswer(t *testing.T) {
	m := &fakeModel{replies: []string{good}}
	r := ask(t, m, baju)
	if r.Refused || len(r.Citations) != 1 || len(m.calls) != 1 {
		t.Fatalf("got %+v after %d calls", r, len(m.calls))
	}
	c := r.Citations[0]
	if c.ProvisionText != baju.Provision.Text || c.Status != "diubah" || len(c.AmendedBy) != 1 {
		t.Errorf("citation %+v", c)
	}
	if m.calls[0][0].Content != SystemPrompt {
		t.Error("system prompt differs")
	}
	if i, j := strings.Index(string(m.schema), `"citations":{`), strings.Index(string(m.schema), `"text":{`); i < 0 || j < i {
		t.Errorf("schema must put citations before text: %s", m.schema)
	}
}

func TestRetryThenVerified(t *testing.T) {
	m := &fakeModel{replies: []string{bad, good}}
	if r := ask(t, m, baju); r.Refused {
		t.Fatalf("got %+v", r)
	}
	last := m.calls[1][len(m.calls[1])-1]
	if len(m.calls) != 2 || !strings.Contains(last.Content, "tidak sama kata demi kata") {
		t.Errorf("no feedback in %q", last.Content)
	}
}

func TestUnverifiedAnswerIsWithheld(t *testing.T) {
	for name, reply := range map[string]string{"bad quote": bad, "not JSON": "Ya, wajib."} {
		m := &fakeModel{replies: []string{reply}}
		r := ask(t, m, baju)
		if !r.Refused || r.RefusalReason != ReasonUnverified || r.Text != "" || len(r.Citations) != 0 || len(m.calls) != 2 {
			t.Errorf("%s: got %+v after %d calls", name, r, len(m.calls))
		}
	}
}

func TestRefusals(t *testing.T) {
	m := &fakeModel{replies: []string{`{"refused":true,"citations":[],"text":""}`}}
	if r := ask(t, m, baju); !r.Refused || r.RefusalReason != ReasonNotFound {
		t.Errorf("model refusal: %+v", r)
	}
	m = &fakeModel{}
	if r := ask(t, m); !r.Refused || r.RefusalReason != ReasonNotFound || len(m.calls) != 0 {
		t.Errorf("nothing retrieved: %+v, %d calls", r, len(m.calls))
	}
}

func TestRefusalShowsRelatedProvisions(t *testing.T) {
	far := baju
	far.Score = relatedMinScore - 1
	m := &fakeModel{replies: []string{`{"refused":true}`}}
	r := ask(t, m, baju, far)
	if len(r.Related) != 1 || r.Related[0].ProvisionText != baju.Provision.Text || r.Related[0].Quote != "" {
		t.Errorf("related = %+v", r.Related)
	}
	if r := ask(t, &fakeModel{replies: []string{good}}, baju); len(r.Related) != 0 {
		t.Errorf("an answer has related provisions: %+v", r.Related)
	}
	m = &fakeModel{replies: []string{strings.Replace(good, "Ya, wajib.", "Pasal ini tidak menjawab pertanyaan.", 1)}}
	if r := ask(t, m, baju); !r.Refused || r.RefusalReason != ReasonNotFound {
		t.Errorf("refusal written as an answer: %+v", r)
	}
}

func TestErrors(t *testing.T) {
	boom := errors.New("boom")
	s := NewService(fakeRetriever{cands: []domain.Candidate{baju}}, &fakeModel{err: boom}, "m", nil)
	if _, err := s.Ask(context.Background(), "Apakah wajib?"); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	for _, q := range []string{"", " a ", strings.Repeat("a", 501)} {
		if _, err := s.Ask(context.Background(), q); !errors.Is(err, ErrInvalidQuestion) {
			t.Errorf("question of %d bytes: err = %v", len(q), err)
		}
	}
}

func TestPromptBudget(t *testing.T) {
	long := baju
	long.Provision.Text = strings.Repeat("kata ", 2000)
	long.Excerpt = "potongan yang cocok"
	m := &fakeModel{replies: []string{`{"refused":true}`}}
	ask(t, m, long)
	if p := m.calls[0][1].Content; !strings.Contains(p, long.Excerpt) || len(p) > 1000 {
		t.Errorf("long provision was not shortened: %d bytes", len(p))
	}
	mid := baju
	mid.Provision.Text = strings.Repeat("kata ", 590)
	if got := fitContext([]domain.Candidate{mid, mid, mid, mid, baju}); len(got) != 4 {
		t.Errorf("kept %d candidates, want 3 long and the short one", len(got))
	}
}
