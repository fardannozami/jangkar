package citation

import (
	"testing"

	"github.com/fardannozami/jangkar/internal/domain"
)

var retrieved = []domain.Provision{
	{Regulation: "PM 99 Tahun 2099", Pasal: "2", Ayat: "1",
		Text: "Setiap Kapal Kecil wajib dilengkapi baju penolong\nsejumlah penumpang dan awak kapal."},
	{Regulation: "PM 99 Tahun 2099", Pasal: "2A",
		Text: "Ketentuan lebih lanjut diatur oleh Direktur Jenderal."},
}

func cite(text, quote string) Answer {
	return Answer{Text: text, Citations: []Citation{{
		Regulation: "PM 99 Tahun 2099", Path: "Pasal 2 ayat (1)", Quote: quote}}}
}

func TestVerifyQuestionFigures(t *testing.T) {
	a := cite("Kapal 30 GT wajib dilengkapi baju penolong.", "wajib dilengkapi baju penolong")
	if Verify(a, retrieved).Valid() {
		t.Error("30 is not in the source and must be rejected without the question")
	}
	if res := VerifyQuestion("Apa kewajiban kapal 30 GT?", a, retrieved); !res.Valid() {
		t.Errorf("figure repeated from the question: %v", res.Problems)
	}
}

func TestVerify(t *testing.T) {
	tests := []struct {
		name string
		ans  Answer
		want []ProblemKind
	}{
		{
			name: "valid quote, whitespace and case differ",
			ans: Answer{Text: "Wajib ada baju penolong.", Citations: []Citation{{
				Regulation: "pm 99 tahun 2099", Path: "Pasal 2  ayat (1)",
				Quote: "wajib dilengkapi baju penolong sejumlah penumpang",
			}}},
		},
		{
			name: "refusal needs no citations",
			ans:  Answer{Refused: true},
		},
		{
			name: "answer without citations",
			ans:  Answer{Text: "Wajib baju penolong."},
			want: []ProblemKind{NoCitations},
		},
		{
			name: "cites a provision that was not retrieved",
			ans: Answer{Text: "Ya.", Citations: []Citation{{
				Regulation: "PM 99 Tahun 2099", Path: "Pasal 7", Quote: "apa saja",
			}}},
			want: []ProblemKind{NotRetrieved},
		},
		{
			name: "paraphrased quote",
			ans: Answer{Text: "Ya.", Citations: []Citation{{
				Regulation: "PM 99 Tahun 2099", Path: "Pasal 2 ayat (1)",
				Quote: "kapal kecil harus membawa jaket pelampung",
			}}},
			want: []ProblemKind{QuoteMismatch},
		},
		{
			name: "empty quote",
			ans: Answer{Text: "Ya.", Citations: []Citation{{
				Regulation: "PM 99 Tahun 2099", Path: "Pasal 2A", Quote: "  ",
			}}},
			want: []ProblemKind{EmptyQuote},
		},
		{
			name: "quote of one common word",
			ans:  cite("Ya.", "kapal"),
			want: []ProblemKind{QuoteTooShort},
		},
		{
			name: "quote cuts a word",
			ans:  cite("Ya.", "etiap kapal kecil wajib"),
			want: []ProblemKind{QuoteMismatch},
		},
		{
			name: "empty answer text",
			ans:  cite(" ", "wajib dilengkapi baju penolong"),
			want: []ProblemKind{EmptyText},
		},
		{
			name: "figure that is not in the source",
			ans:  cite("Wajib membawa 12 baju penolong.", "wajib dilengkapi baju penolong"),
			want: []ProblemKind{UngroundedNumber},
		},
		{
			name: "figure and article from the citation itself",
			ans:  cite("Menurut Pasal 2 ayat (1) PM 99 Tahun 2099, wajib.", "wajib dilengkapi baju penolong"),
		},
		{
			name: "article that was not cited",
			ans:  cite("Menurut Pasal 99, wajib.", "wajib dilengkapi baju penolong"),
			want: []ProblemKind{UngroundedPasal},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := Verify(tt.ans, retrieved)
			if len(res.Problems) != len(tt.want) {
				t.Fatalf("problems = %v, want %v", res.Problems, tt.want)
			}
			for i, k := range tt.want {
				if res.Problems[i].Kind != k {
					t.Errorf("problem %d = %s, want %s", i, res.Problems[i].Kind, k)
				}
			}
			if res.Valid() != (len(tt.want) == 0) {
				t.Errorf("Valid() = %v", res.Valid())
			}
		})
	}
}
