// Package dataset builds the fine-tuning data from parsed provisions: grounded
// questions, distractor provisions, extractive answers and refusals.
//
// It teaches behaviour, not knowledge. Every answer is taken from its quote,
// and every example passes the same citation verifier as the service.
package dataset

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fardannozami/jangkar/internal/answer"
	"github.com/fardannozami/jangkar/internal/citation"
	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/ingest"
	"github.com/fardannozami/jangkar/internal/llm"
)

type Options struct {
	Seed            int64
	ValRegulations  []string // held out for validation; must exist in the input
	GoldenQuestions []string // evaluation questions that must not appear
	MaxDistractors  int      // per example; 0 means 4
	// GoldenSources are the provisions (see SourceKey) that answer golden
	// questions. They are left out of the training split altogether.
	GoldenSources map[string]bool
	RefusalRatio  float64 // share of examples that are refusals, in [0, 1)
}

// Example is one JSONL line in the chat format the notebook reads.
type Example struct {
	Messages []llm.Message `json:"messages"`
}

const (
	defaultDistractors = 4

	// maxExampleChars keeps an example within 4096 tokens. Indonesian legal
	// text is about 3 characters per token; 2.2 leaves a wide margin. The
	// notebook still measures real token counts.
	maxExampleChars = 9000

	// Same limits as the service (internal/answer) and ingest: a provision longer
	// than maxProvisionChars is shown as one excerpt.
	maxProvisionChars = answer.MaxProvisionChars
	maxExcerptChars   = ingest.MaxChunkChars

	maxPerProvision = 6 // so that "Ketentuan Umum" articles do not dominate
)

// unit is a provision as it is shown in a prompt.
type unit struct {
	key      string
	pasalKey string
	full     domain.Provision
	shown    domain.Provision
	body     string // shown text without the excerpt heading
	norm     string // normalised body, padded with spaces
	words    map[string]bool
}

type candidate struct {
	qa
	source *unit
}

// SourceKey identifies a provision in Options.GoldenSources.
func SourceKey(regulation, path string) string { return regulation + "|" + path }

// Generate builds training and validation examples. Regulations are never
// shared between the two. The same input and options give the same output.
func Generate(provisions []domain.Provision, opts Options) (train, val []Example, err error) {
	if opts.RefusalRatio < 0 || opts.RefusalRatio >= 1 || math.IsNaN(opts.RefusalRatio) {
		return nil, nil, fmt.Errorf("refusal ratio %v is outside [0, 1)", opts.RefusalRatio)
	}
	if opts.MaxDistractors < 0 {
		return nil, nil, fmt.Errorf("max distractors %d is negative", opts.MaxDistractors)
	}
	if opts.MaxDistractors == 0 {
		opts.MaxDistractors = defaultDistractors
	}

	known := map[string]bool{}
	for _, p := range provisions {
		known[regKey(p.Regulation)] = true
	}
	held := map[string]bool{}
	for _, r := range opts.ValRegulations {
		if !known[regKey(r)] {
			return nil, nil, fmt.Errorf("validation regulation %q is not in the corpus", r)
		}
		held[regKey(r)] = true
	}
	var trainP, valP []domain.Provision
	for _, p := range provisions {
		if opts.GoldenSources[SourceKey(p.Regulation, p.Path())] && !held[regKey(p.Regulation)] {
			continue
		}
		if held[regKey(p.Regulation)] {
			valP = append(valP, p)
		} else {
			trainP = append(trainP, p)
		}
	}

	seen := newQuestionSet(opts.GoldenQuestions)
	// Validation goes first: a question both sides could ask stays there.
	if val, err = generateSplit(valP, opts, seen, 2); err != nil {
		return nil, nil, fmt.Errorf("validation: %w", err)
	}
	if train, err = generateSplit(trainP, opts, seen, 1); err != nil {
		return nil, nil, fmt.Errorf("training: %w", err)
	}
	return train, val, nil
}

func generateSplit(provisions []domain.Provision, opts Options, seen *questionSet, stream uint64) ([]Example, error) {
	if len(provisions) == 0 {
		return nil, errors.New("no regulations on this side of the split")
	}
	rng := rand.New(rand.NewPCG(uint64(opts.Seed), stream))
	units := makeUnits(provisions)
	cands := candidates(newBuilder(rng, provisions), units, seen)
	rng.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })

	refusals := int(math.Round(opts.RefusalRatio * float64(len(cands))))
	var out []Example
	for _, c := range cands {
		if refusals > 0 {
			if ds := distractors(rng, units, c, opts.MaxDistractors, true); len(ds) > 0 {
				ex, err := example(c.question, ds, citation.Answer{Refused: true, Citations: []citation.Citation{}})
				if err != nil {
					return nil, err
				}
				out = append(out, ex)
				refusals--
				continue
			}
			// Everything else might answer it: only usable as a normal example.
		}
		ex, err := positive(rng, units, c, opts.MaxDistractors)
		if err != nil {
			return nil, err
		}
		out = append(out, ex)
	}
	if len(out) == 0 {
		return nil, errors.New("no question could be formed from the provisions")
	}
	rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out, nil
}

func positive(rng *rand.Rand, units []*unit, c candidate, maxDistractors int) (Example, error) {
	shown := append(distractors(rng, units, c, maxDistractors, false), c.source.shown)
	rng.Shuffle(len(shown), func(i, j int) { shown[i], shown[j] = shown[j], shown[i] })

	p := c.source.full
	text := c.text
	if !strings.HasPrefix(text, "Ya, ") && !strings.HasPrefix(text, "Tidak. ") && rng.IntN(4) == 0 {
		text = fmt.Sprintf("%s %s menyatakan: %s", p.Regulation, p.Path(), text)
	}
	a := citation.Answer{
		Citations: []citation.Citation{{Regulation: p.Regulation, Path: p.Path(), Quote: c.quote}},
		Text:      text,
	}
	if !strings.Contains(c.source.body, c.quote) {
		return Example{}, fmt.Errorf("%s %s: quote is not in the shown text", p.Regulation, p.Path())
	}
	if res := citation.Verify(a, shown); !res.Valid() {
		return Example{}, fmt.Errorf("%s %s: generated answer fails verification: %v", p.Regulation, p.Path(), res.Problems)
	}
	return example(c.question, shown, a)
}

func example(question string, shown []domain.Provision, a citation.Answer) (Example, error) {
	reply, err := marshal(a)
	if err != nil {
		return Example{}, err
	}
	ex := Example{Messages: append(answer.Messages(question, shown), llm.Message{Role: llm.Assistant, Content: reply})}
	if n := ex.chars(); n > maxExampleChars {
		return Example{}, fmt.Errorf("example for %q has %d characters, limit %d", question, n, maxExampleChars)
	}
	return ex, nil
}

func (e Example) chars() int {
	n := 0
	for _, m := range e.Messages {
		n += utf8.RuneCountInString(m.Content)
	}
	return n
}

func candidates(b *builder, units []*unit, seen *questionSet) []candidate {
	var out []candidate
	for i := 0; i < len(units); {
		j := i
		for j < len(units) && units[j].key == units[i].key {
			j++
		}
		var found []candidate
		for _, st := range statements(units[i].full.Text) {
			k := slices.IndexFunc(units[i:j], func(u *unit) bool { return strings.Contains(u.body, st.raw) })
			if k < 0 {
				continue // cut in two by the excerpt boundary
			}
			q, ok := b.build(st)
			if !ok {
				continue
			}
			if b.rng.IntN(3) == 0 {
				q.question = withRegulation(q.question, b.pick("menurut", "berdasarkan", "dalam")+" "+units[i].full.Regulation)
			}
			found = append(found, candidate{q, units[i+k]})
		}
		b.rng.Shuffle(len(found), func(x, y int) { found[x], found[y] = found[y], found[x] })
		kept := 0
		for _, c := range found {
			if kept < maxPerProvision && seen.add(c.question) {
				out = append(out, c)
				kept++
			}
		}
		i = j
	}
	return out
}

func withRegulation(question, suffix string) string {
	end := question[len(question)-1:]
	return strings.TrimSuffix(question, end) + " " + suffix + end
}

// makeUnits prepares provisions for prompts. Provisions that share a citation
// but not a text are left out: a quote could not be traced to one of them.
func makeUnits(provisions []domain.Provision) []*unit {
	texts := map[string]string{}
	ambiguous := map[string]bool{}
	for _, p := range provisions {
		k := provisionKey(p)
		if t, ok := texts[k]; ok && t != p.Text {
			ambiguous[k] = true
		}
		texts[k] = p.Text
	}
	done := map[string]bool{}
	var out []*unit
	for _, p := range provisions {
		k := provisionKey(p)
		if ambiguous[k] || done[k] || strings.TrimSpace(p.Text) == "" {
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(p.Text), ":") { // "Ketentuan Pasal 97 diubah sehingga berbunyi:"
			continue
		}
		done[k] = true
		head := ""
		bodies := []string{p.Text}
		if utf8.RuneCountInString(p.Text) > maxProvisionChars {
			head = excerptHead(p)
			bodies = excerpts(p.Text)
		}
		for _, body := range bodies {
			shown := p
			shown.Text = head + body
			norm := normalize(body)
			out = append(out, &unit{
				key: k, pasalKey: regKey(p.Regulation) + "|" + p.Pasal + "|" + p.Angka + "|" + p.TargetPasal,
				full: p, shown: shown, body: body, norm: " " + norm + " ", words: contentWords(norm),
			})
		}
	}
	return out
}

// excerptHead mirrors the heading line ingest puts on every chunk, because the
// service shows such a chunk in place of a very long provision.
func excerptHead(p domain.Provision) string {
	head := p.Regulation + " " + p.Path()
	for _, h := range []string{p.Bab, p.Bagian, p.Paragraf} {
		if h != "" {
			head += " | " + h
		}
	}
	return head + "\n"
}

// excerpts splits a text on line boundaries. Lines too long for one excerpt are
// dropped; they are rare and cannot be quoted whole.
func excerpts(text string) []string {
	var out []string
	cur := ""
	for _, line := range strings.Split(text, "\n") {
		n := utf8.RuneCountInString(line)
		if cur != "" && utf8.RuneCountInString(cur)+n+1 > maxExcerptChars {
			out = append(out, cur)
			cur = ""
		}
		switch {
		case n > maxExcerptChars:
		case cur == "":
			cur = line
		default:
			cur += "\n" + line
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// distractors picks provisions that do not answer c. About half are hard: they
// share a regulation or words with the question.
func distractors(rng *rand.Rand, units []*unit, c candidate, limit int, refusal bool) []domain.Provision {
	type scored struct {
		u     *unit
		score int
	}
	asked := contentWords(normalize(c.question + " " + c.topic))
	var pool []scored
	for _, u := range units {
		if u.key == c.source.key || (refusal && u.pasalKey == c.source.pasalKey) || answers(u, c, refusal) {
			continue
		}
		s := scored{u: u, score: 2 * overlap(asked, u.words)}
		if regKey(u.full.Regulation) == regKey(c.source.full.Regulation) {
			s.score++
		}
		pool = append(pool, s)
	}
	rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })

	want := 1 + rng.IntN(limit)
	hard := (want + 1) / 2
	ranked := slices.Clone(pool)
	slices.SortStableFunc(ranked, func(a, b scored) int { return b.score - a.score })
	top := ranked[:min(len(ranked), 4*hard)]
	rng.Shuffle(len(top), func(i, j int) { top[i], top[j] = top[j], top[i] })

	budget := maxExampleChars - utf8.RuneCountInString(answer.SystemPrompt) - 200 - utf8.RuneCountInString(c.question)
	if !refusal {
		// The quote and the answer text repeat the source; escaping adds a little.
		budget -= promptChars(c.source.shown) + 3*utf8.RuneCountInString(c.quote) + 300
	}
	var out []domain.Provision
	used := map[string]bool{}
	take := func(from []scored, n int) {
		for _, s := range from {
			if n == 0 {
				return
			}
			if cost := promptChars(s.u.shown); !used[s.u.key] && cost <= budget {
				used[s.u.key] = true
				budget -= cost
				out = append(out, s.u.shown)
				n--
			}
		}
	}
	take(top, hard)
	take(pool, want-len(out))
	return out
}

func promptChars(p domain.Provision) int {
	return utf8.RuneCountInString(p.Text) + utf8.RuneCountInString(p.Regulation) + utf8.RuneCountInString(p.Path()) + 40
}

// answers reports whether u could plausibly answer the question as well. It
// errs on the side of yes: a missing distractor costs nothing, a wrong refusal
// teaches the model to refuse.
func answers(u *unit, c candidate, refusal bool) bool {
	same := 0.75
	if refusal {
		same = 0.6
	}
	if n := len(c.content); n > 0 && float64(overlap(c.content, u.words)) >= same*float64(n) {
		return true // a near duplicate, such as the same article in an amendment
	}
	if c.kind == definition {
		term := normalize(c.topic)
		for _, phrase := range []string{term + " adalah", term + " ialah", term + " merupakan", term + " yang selanjutnya", term + " selanjutnya", "disebut " + term, "dimaksud dengan " + term} {
			if strings.Contains(u.norm, " "+phrase+" ") {
				return true
			}
		}
		return false
	}
	if !slices.ContainsFunc(cues[c.kind], func(w string) bool { return strings.Contains(u.norm, " "+w+" ") }) {
		return false
	}
	topic := contentWords(normalize(c.topic))
	if len(topic) == 0 {
		return true
	}
	return overlap(topic, u.words) >= int(math.Ceil(0.6*float64(len(topic))))
}

// WriteJSONL writes one example per line.
func WriteJSONL(w io.Writer, examples []Example) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, e := range examples {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return nil
}

func marshal(v any) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSpace(b.String()), nil
}
