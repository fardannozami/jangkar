package retrieval

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/infra/postgres"
)

type fakes struct {
	query     postgres.SearchQuery
	scores    []float64
	rerankErr error
}

func (f *fakes) Search(_ context.Context, q postgres.SearchQuery) ([]domain.Candidate, error) {
	f.query = q
	return []domain.Candidate{{ID: 1}, {ID: 2}, {ID: 3}}, nil
}
func (f *fakes) Embed(context.Context, []string) ([][]float32, error) { return [][]float32{{1}}, nil }
func (f *fakes) Rerank(context.Context, string, []string) ([]float64, error) {
	return f.scores, f.rerankErr
}

func TestRetrieve(t *testing.T) {
	tests := []struct {
		name string
		f    fakes
		want []int64
	}{
		{"reorders and drops irrelevant", fakes{scores: []float64{-9, 1, 3}}, []int64{3, 2}},
		{"nothing relevant", fakes{scores: []float64{-9, -9, -9}}, nil},
		{"degrades to fusion order", fakes{rerankErr: errors.New("down")}, []int64{1, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.f
			got, err := New(&f, &f, &f, Options{Candidates: 20, TopK: 2, MinScore: -2}).
				Retrieve(context.Background(), "Apa isi pasal 12a ayat (3) tentang & | ! ' lambung?")
			if err != nil {
				t.Fatal(err)
			}
			var ids []int64
			for _, c := range got {
				ids = append(ids, c.ID)
			}
			if !slices.Equal(ids, tt.want) {
				t.Errorf("got %v, want %v", ids, tt.want)
			}
			if f.query.Pasal != "12A" || f.query.Ayat != "3" {
				t.Errorf("article = %q %q", f.query.Pasal, f.query.Ayat)
			}
			if want := []string{"isi", "pasal", "12a", "ayat", "3", "lambung"}; !slices.Equal(f.query.Terms, want) {
				t.Errorf("terms = %q", f.query.Terms)
			}
		})
	}
}
