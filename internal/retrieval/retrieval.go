// Package retrieval finds the provisions most relevant to a question.
package retrieval

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/infra/postgres"
	"github.com/fardannozami/jangkar/internal/llm"
)

type Searcher interface {
	Search(ctx context.Context, q postgres.SearchQuery) ([]domain.Candidate, error)
}

type Options struct {
	Candidates int     // fused candidates passed to the reranker
	TopK       int     // provisions returned
	MinScore   float64 // reranker logit below which a provision is irrelevant
}

type Retriever struct {
	store    Searcher
	embedder llm.Embedder
	reranker llm.Reranker // nil disables reranking
	opts     Options
}

func New(store Searcher, embedder llm.Embedder, reranker llm.Reranker, opts Options) *Retriever {
	return &Retriever{store: store, embedder: embedder, reranker: reranker, opts: opts}
}

// Retrieve returns up to TopK provisions, best first. An empty result means
// nothing in the corpus is relevant enough.
func (r *Retriever) Retrieve(ctx context.Context, question string) ([]domain.Candidate, error) {
	vecs, err := r.embedder.Embed(ctx, []string{question})
	if err != nil {
		return nil, fmt.Errorf("embed question: %w", err)
	}
	pasal, ayat := articleRef(question)
	cands, err := r.store.Search(ctx, postgres.SearchQuery{
		Text: question, Terms: terms(question), Embedding: vecs[0],
		Pasal: pasal, Ayat: ayat, Limit: r.opts.Candidates,
	})
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	if len(cands) == 0 {
		return nil, nil
	}

	if r.reranker != nil {
		docs := make([]string, len(cands))
		for i, c := range cands {
			docs[i] = c.Excerpt
		}
		scores, err := r.reranker.Rerank(ctx, question, docs)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			// Fusion order is still useful, and the citation verifier does not
			// depend on the reranker, so degrade instead of failing.
			slog.WarnContext(ctx, "reranker unavailable, using fusion order", "err", err)
		default:
			for i := range cands {
				cands[i].Score = scores[i]
			}
			slices.SortStableFunc(cands, func(a, b domain.Candidate) int {
				switch {
				case a.Score > b.Score:
					return -1
				case a.Score < b.Score:
					return 1
				}
				return 0
			})
			cands = slices.DeleteFunc(cands, func(c domain.Candidate) bool { return c.Score < r.opts.MinScore })
		}
	}
	if len(cands) > r.opts.TopK {
		cands = cands[:r.opts.TopK]
	}
	return cands, nil
}

var (
	reWord    = regexp.MustCompile(`[\p{L}\p{N}]+`)
	reArticle = regexp.MustCompile(`(?i)\bpasal\s+(\d+[a-z]?)\b(?:\s+ayat\s+\(?(\d+[a-z]?)\)?)?`)
)

// stopwords are question words and particles that match almost every article.
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`ada adalah agar akan antara apa apabila apakah atas atau bagaimana bagi bahwa
		berapa boleh bisa dalam dan dapat dari dengan di dimana harus itu ini jika juga kah kalau kapan ke kepada
		mana mengenai menurut oleh pada para perlu saja saya sebagai secara seperti serta siapa suatu sudah supaya
		tentang terhadap tersebut tidak untuk yang ya`) {
		stopwords[w] = true
	}
}

// terms extracts full-text search terms. They contain only letters and digits,
// so they are safe inside to_tsquery.
func terms(question string) []string {
	var out []string
	for _, w := range reWord.FindAllString(strings.ToLower(question), -1) {
		if !stopwords[w] && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

func articleRef(question string) (pasal, ayat string) {
	m := reArticle.FindStringSubmatch(question)
	if m == nil {
		return "", ""
	}
	return strings.ToUpper(m[1]), strings.ToLower(m[2])
}
