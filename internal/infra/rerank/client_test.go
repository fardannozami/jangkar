package rerank

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestRerank(t *testing.T) {
	tests := map[string]struct {
		body string
		want []float64 // nil means an error
	}{
		"input order":   {`{"results":[{"index":1,"relevance_score":2.5},{"index":0,"relevance_score":-3}]}`, []float64{-3, 2.5}},
		"missing score": {`{"results":[{"index":1,"relevance_score":2.5}]}`, nil},
		"duplicate":     {`{"results":[{"index":1,"relevance_score":1},{"index":1,"relevance_score":1}]}`, nil},
		"out of range":  {`{"results":[{"index":9,"relevance_score":1},{"index":0,"relevance_score":1}]}`, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(tt.body)) }))
			defer srv.Close()
			got, err := New(srv.URL+"/").Rerank(context.Background(), "q", []string{"a", "b"})
			if (err != nil) != (tt.want == nil) || !slices.Equal(got, tt.want) {
				t.Errorf("got %v, %v", got, err)
			}
		})
	}
}
