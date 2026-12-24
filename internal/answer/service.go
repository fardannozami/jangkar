package answer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fardannozami/jangkar/internal/citation"
	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/llm"
)

const (
	MinQuestion = 3
	MaxQuestion = 500

	// maxAttempts is the first answer plus one correction.
	maxAttempts = 2

	// Prompt budget. Indonesian legal text is about 3 characters per token, so
	// this leaves room for the system prompt, a retry and the reply in 8192 tokens.
	MaxProvisionChars = 3000
	maxContextChars   = 11000
)

// reNoAnswer finds refusals written as an answer.
var reNoAnswer = regexp.MustCompile(`\b(tidak (menjawab|menyebutkan|disebutkan|dijelaskan|menjelaskan|ditemukan)|tidak ada (ketentuan|informasi|pasal))\b`)

// ErrInvalidQuestion is returned for questions that are empty or too long.
var ErrInvalidQuestion = fmt.Errorf("question must be %d to %d characters", MinQuestion, MaxQuestion)

type Retriever interface {
	Retrieve(ctx context.Context, question string) ([]domain.Candidate, error)
}

// Trace is what happened while answering, for logs and evaluation.
type Trace struct {
	Question  string
	Retrieved []domain.Candidate
	Response  Response
	Attempts  int
	Problems  []citation.Problem // of the last attempt, when unverified
}

type Service struct {
	retriever Retriever
	model     llm.ChatModel
	modelName string
	record    func(context.Context, Trace) // optional
}

func NewService(r Retriever, m llm.ChatModel, modelName string, record func(context.Context, Trace)) *Service {
	return &Service{retriever: r, model: m, modelName: modelName, record: record}
}

// Ask answers a question. The result is either verified or a refusal: an answer
// whose citations fail verification never leaves this function.
func (s *Service) Ask(ctx context.Context, question string) (Response, error) {
	t, err := s.Trace(ctx, question)
	if err != nil {
		return Response{}, err
	}
	if s.record != nil {
		s.record(ctx, t)
	}
	return t.Response, nil
}

// Trace is Ask with the intermediate steps.
func (s *Service) Trace(ctx context.Context, question string) (Trace, error) {
	start := time.Now()
	question = strings.Join(strings.Fields(strings.ToValidUTF8(strings.ReplaceAll(question, "\x00", ""), "")), " ")
	if n := utf8.RuneCountInString(question); n < MinQuestion || n > MaxQuestion {
		return Trace{}, ErrInvalidQuestion
	}
	t := Trace{Question: question}
	finish := func(r Response) (Trace, error) {
		if r.Citations == nil {
			r.Citations = []CitedProvision{}
		}
		r.Related = []CitedProvision{}
		if r.Refused {
			r.Related = related(t.Retrieved)
		}
		r.Model = s.modelName
		r.LatencyMS = time.Since(start).Milliseconds()
		t.Response = r
		return t, nil
	}

	cands, err := s.retriever.Retrieve(ctx, question)
	if err != nil {
		return Trace{}, err
	}
	cands = fitContext(cands)
	t.Retrieved = cands
	if len(cands) == 0 {
		return finish(Response{Refused: true, RefusalReason: ReasonNotFound})
	}

	shown := make([]domain.Provision, len(cands))
	full := make([]domain.Provision, len(cands))
	for i, c := range cands {
		shown[i], full[i] = promptProvision(c), c.Provision
	}
	msgs := Messages(question, shown)
	schema := answerSchema(full)

	for t.Attempts < maxAttempts {
		t.Attempts++
		raw, err := s.model.Chat(ctx, msgs, schema)
		if errors.Is(err, llm.ErrTruncated) {
			msgs = append(Messages(question, shown), llm.Message{Role: llm.User,
				Content: "Jawaban sebelumnya terlalu panjang. Jawab lebih singkat dengan format JSON yang diminta."})
			continue
		}
		if err != nil {
			return Trace{}, fmt.Errorf("chat: %w", err)
		}

		var a citation.Answer
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			msgs = retryMessages(question, shown, raw, "Balasan bukan JSON yang valid.")
			continue
		}
		if a.Refused || reNoAnswer.MatchString(strings.ToLower(a.Text)) {
			return finish(Response{Refused: true, RefusalReason: ReasonNotFound})
		}
		res := citation.VerifyQuestion(question, a, full)
		t.Problems = res.Problems
		if res.Valid() {
			return finish(Response{Text: strings.TrimSpace(a.Text), Citations: cited(a.Citations, cands)})
		}
		msgs = retryMessages(question, shown, raw, feedback(res.Problems))
	}
	slog.InfoContext(ctx, "answer withheld", "problems", fmt.Sprint(t.Problems))
	return finish(Response{Refused: true, RefusalReason: ReasonUnverified})
}

// fitContext keeps the best candidates that fit the prompt budget.
func fitContext(cands []domain.Candidate) []domain.Candidate {
	total := 0
	var out []domain.Candidate
	for _, c := range cands {
		n := utf8.RuneCountInString(promptProvision(c).Text)
		if total+n > maxContextChars {
			continue
		}
		total += n
		out = append(out, c)
	}
	return out
}

// promptProvision shows only the matching part of very long provisions, such as
// a "Ketentuan Umum" article with sixty definitions.
func promptProvision(c domain.Candidate) domain.Provision {
	p := c.Provision
	if utf8.RuneCountInString(p.Text) > MaxProvisionChars {
		p.Text = c.Excerpt
	}
	return p
}

func retryMessages(question string, shown []domain.Provision, reply, problem string) []llm.Message {
	return append(Messages(question, shown),
		llm.Message{Role: llm.Assistant, Content: reply},
		llm.Message{Role: llm.User, Content: "Jawaban ditolak pemeriksa kutipan. " + problem +
			" Perbaiki dengan format JSON yang sama, atau tolak jika ketentuan tidak menjawab pertanyaan."})
}

func feedback(problems []citation.Problem) string {
	var parts []string
	for _, p := range problems {
		src := p.Citation.Regulation + " " + p.Citation.Path
		switch p.Kind {
		case citation.NoCitations:
			parts = append(parts, "Tidak ada kutipan.")
		case citation.NotRetrieved:
			parts = append(parts, fmt.Sprintf("%s tidak ada dalam ketentuan yang diberikan.", src))
		case citation.EmptyQuote, citation.QuoteTooShort:
			parts = append(parts, fmt.Sprintf("Kutipan dari %s kosong atau terlalu pendek.", src))
		case citation.QuoteMismatch:
			parts = append(parts, fmt.Sprintf("Kutipan dari %s tidak sama kata demi kata dengan teks aslinya.", src))
		case citation.EmptyText:
			parts = append(parts, `"text" kosong.`)
		case citation.CutNegation:
			parts = append(parts, fmt.Sprintf("Kutipan dari %s menghilangkan kata seperti \"tidak\" tepat di depannya.", src))
		case citation.UngroundedDuty, citation.UngroundedPermission:
			parts = append(parts, fmt.Sprintf("Jawaban memakai kata %q, tetapi kutipannya tidak menyatakan hal itu.", p.Detail))
		case citation.UngroundedLink, citation.UngroundedNegation, citation.UngroundedNumber, citation.UngroundedPasal, citation.UngroundedTerm:
			parts = append(parts, fmt.Sprintf("%q di dalam jawaban tidak ada di ketentuan yang dikutip.", p.Detail))
		}
	}
	return strings.Join(parts, " ")
}

func cited(citations []citation.Citation, cands []domain.Candidate) []CitedProvision {
	out := []CitedProvision{}
	seen := map[citation.Citation]bool{}
	for _, c := range citations {
		if seen[c] {
			continue
		}
		seen[c] = true
		for _, cand := range cands {
			if citation.SameSource(c, cand.Provision) {
				out = append(out, provisionView(cand, strings.TrimSpace(c.Quote)))
				break
			}
		}
	}
	return out
}

const (
	maxRelated = 3
	// relatedMinScore keeps out provisions that merely share a word or two.
	relatedMinScore = -3
)

// related picks what a refusal shows instead of an answer: the law itself, for
// the reader to judge.
func related(cands []domain.Candidate) []CitedProvision {
	out := []CitedProvision{}
	for _, c := range cands {
		if len(out) < maxRelated && c.Score >= relatedMinScore {
			out = append(out, provisionView(c, ""))
		}
	}
	return out
}

func provisionView(c domain.Candidate, quote string) CitedProvision {
	p := c.Provision
	v := CitedProvision{
		Regulation: p.Regulation, Path: p.Path(), Quote: quote, ProvisionText: p.Text,
		Bab: p.Bab, Judul: c.Meta.Judul, Status: c.Meta.Status,
		StatusCheckedAt: c.Meta.StatusCheckedAt, URLSumber: c.Meta.URLSumber,
		AmendedBy: []Amendment{},
	}
	for _, r := range c.AmendedBy {
		v.AmendedBy = append(v.AmendedBy, Amendment{Regulation: r.Regulation, Tipe: string(r.Tipe)})
	}
	return v
}

// answerSchema constrains decoding to the answer format. Sources are limited to
// the retrieved ones, so the model cannot even spell another regulation; the
// verifier still checks everything.
func answerSchema(provisions []domain.Provision) json.RawMessage {
	var regs, paths []string
	seen := map[string]bool{}
	for _, p := range provisions {
		if !seen[p.Regulation] {
			seen[p.Regulation] = true
			regs = append(regs, p.Regulation)
		}
		if path := p.Path(); !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	type object = map[string]any
	// Structs, not maps: decoding follows the order of the properties.
	type citationProps struct {
		Regulation any `json:"regulation"`
		Path       any `json:"path"`
		Quote      any `json:"quote"`
	}
	type answerProps struct {
		Refused   any `json:"refused"`
		Citations any `json:"citations"`
		Text      any `json:"text"`
	}
	schema, err := json.Marshal(object{
		"type":     "object",
		"required": []string{"refused", "citations", "text"},
		"properties": answerProps{
			Refused: object{"type": "boolean"},
			Citations: object{"type": "array", "maxItems": 4, "items": object{
				"type":     "object",
				"required": []string{"regulation", "path", "quote"},
				"properties": citationProps{
					Regulation: object{"type": "string", "enum": regs},
					Path:       object{"type": "string", "enum": paths},
					Quote:      object{"type": "string"},
				},
			}},
			Text: object{"type": "string"},
		},
	})
	if err != nil {
		panic(err) // only strings and maps
	}
	return schema
}
