package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/llm"
)

// EmbeddingDim is fixed by the chunks.embedding column in migrations/.
const EmbeddingDim = 1024

const (
	embedBatch    = 16
	MaxChunkChars = 1200 // about 400 tokens; the reranker accepts 2048
)

type Store interface {
	RetireMissing(ctx context.Context, keep []domain.RegulationID) ([]string, error)
	UpsertRegulation(ctx context.Context, r domain.Regulation) (contentHash string, err error)
	ReplaceProvisions(ctx context.Context, reg domain.RegulationID, hash string, provisions []domain.Provision, chunks [][]domain.Chunk) error
	ReplaceAmendments(ctx context.Context, source domain.RegulationID, targets map[domain.RegulationID]domain.Amendment) error
}

type Ingester struct {
	store      Store
	embedder   llm.Embedder
	embedModel string
}

func New(store Store, embedder llm.Embedder, embedModel string) *Ingester {
	return &Ingester{store: store, embedder: embedder, embedModel: embedModel}
}

// Run makes the database match docs, which must be the whole corpus: a stored
// regulation that is not in docs can no longer be cited. It is safe to repeat: unchanged documents are not
// embedded again, and metadata such as the status is always updated.
func (in *Ingester) Run(ctx context.Context, docs []Document) error {
	var ids []domain.RegulationID
	for _, d := range docs {
		ids = append(ids, d.Meta.ID)
	}
	retired, err := in.store.RetireMissing(ctx, ids)
	if err != nil {
		return err
	}
	for _, r := range retired {
		slog.Warn("regulation is not in the manifest and is no longer cited", "regulation", r)
	}

	hashes := map[domain.RegulationID]string{}
	for _, d := range docs {
		h, err := in.store.UpsertRegulation(ctx, d.Meta)
		if err != nil {
			return fmt.Errorf("%s: %w", d.Meta.ID, err)
		}
		hashes[d.Meta.ID] = h
	}
	// The amendment graph goes in before any new text becomes searchable, so
	// superseded articles are never citable, not even while ingesting.
	for _, d := range docs {
		if len(d.Changes) > 0 && len(d.Amends) == 0 {
			slog.Warn("regulation changes articles of a regulation that is not in the corpus", "regulation", d.Meta.ID.String())
		}
		if err := in.store.ReplaceAmendments(ctx, d.Meta.ID, d.Amends); err != nil {
			return fmt.Errorf("%s: amendments: %w", d.Meta.ID, err)
		}
	}
	for _, d := range docs {
		if err := in.content(ctx, d, hashes[d.Meta.ID]); err != nil {
			return fmt.Errorf("%s: %w", d.Meta.ID, err)
		}
	}
	return nil
}

func (in *Ingester) content(ctx context.Context, d Document, stored string) error {
	chunks := make([][]domain.Chunk, len(d.Provisions))
	var flat []*domain.Chunk
	for i, p := range d.Provisions {
		for _, text := range chunkTexts(p) {
			chunks[i] = append(chunks[i], domain.Chunk{Text: text})
		}
		for j := range chunks[i] {
			flat = append(flat, &chunks[i][j])
		}
	}

	raw, err := json.Marshal([]any{in.embedModel, EmbeddingDim, d.Provisions, chunks})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	if hash == stored {
		slog.Info("unchanged", "regulation", d.Meta.ID.String(), "provisions", len(d.Provisions))
		return nil
	}

	for start := 0; start < len(flat); start += embedBatch {
		batch := flat[start:min(start+embedBatch, len(flat))]
		texts := make([]string, len(batch))
		for i, c := range batch {
			texts[i] = c.Text
		}
		vecs, err := in.embedder.Embed(ctx, texts)
		if err != nil {
			return fmt.Errorf("embed: %w", err)
		}
		for i, v := range vecs {
			if len(v) != EmbeddingDim {
				return fmt.Errorf("embedding model %s returns %d dimensions, the schema needs %d", in.embedModel, len(v), EmbeddingDim)
			}
			batch[i].Embedding = v
		}
		slog.Info("embedding", "regulation", d.Meta.ID.String(), "done", start+len(batch), "total", len(flat))
	}
	return in.store.ReplaceProvisions(ctx, d.Meta.ID, hash, d.Provisions, chunks)
}

// chunkTexts splits a provision into retrieval units, on line or sentence
// boundaries. Each unit starts with its citation and headings, which carry
// words the article itself often leaves out.
func chunkTexts(p domain.Provision) []string {
	head := p.Regulation + " " + p.Path()
	for _, h := range []string{p.Bab, p.Bagian, p.Paragraf} {
		if h != "" {
			head += " | " + h
		}
	}

	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, head+"\n"+cur.String())
			cur.Reset()
		}
	}
	add := func(piece, sep string) {
		if cur.Len() > 0 && utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(piece) > MaxChunkChars {
			flush()
		}
		if cur.Len() > 0 {
			cur.WriteString(sep)
		}
		cur.WriteString(piece)
	}
	for _, line := range strings.Split(p.Text, "\n") {
		if utf8.RuneCountInString(line) <= MaxChunkChars {
			add(line, "\n")
			continue
		}
		for _, word := range strings.Fields(line) {
			add(word, " ")
		}
	}
	flush()
	return out
}
