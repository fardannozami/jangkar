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

// Every case here passed an earlier version of the verifier.
func TestVerifyMisleading(t *testing.T) {
	law := []domain.Provision{{Regulation: "R", Pasal: "7", Ayat: "1", Text: "Pemilik wajib melapor paling lambat 7 (tujuh) hari. " +
		"Izin tidak diberikan kepada pemilik kapal. Jarak paling dekat 2,5 meter dari dasar. Denda paling banyak Rp300.000.000,00 (tiga ratus juta rupiah)."}}
	const report = "wajib melapor paling lambat 7 (tujuh) hari"
	tests := []struct {
		name, question, quote, text string
		want                        ProblemKind // empty when valid
	}{
		{"truncated amount", "", "denda paling banyak Rp300", "Ada denda.", QuoteMismatch},
		{"truncated decimal", "", "5 meter dari dasar", "Ada jarak.", QuoteMismatch},
		{"amount without its start", "", "000.000,00 (tiga ratus juta rupiah)", "Ada denda.", QuoteMismatch},
		{"whole amount", "", "denda paling banyak Rp300.000.000,00", "Paling banyak Rp300.000.000,00.", ""},
		{"false figure in the question", "Benarkah 30 hari?", report, "Ya, 30 hari.", UngroundedNumber},
		{"ship size in the question", "Kapal 30 GT wajib lapor?", report, "Kapal 30 GT wajib melapor dalam 7 hari.", ""},
		{"ship size reused as a deadline", "Kapal 30 GT wajib lapor?", report, "Dalam 30 hari.", UngroundedNumber},
		{"ship length in the question", "Kapal panjang 30 meter wajib lapor?", report, "Kapal dengan panjang 30 meter wajib melapor.", ""},
		{"length that is not the ship's", "Benarkah jaraknya 30 meter?", report, "Ya, 30 meter.", UngroundedNumber},
		{"spelled-out figure", "", report, "Batasnya tiga puluh hari.", UngroundedNumber},
		{"right spelled-out figure", "", report, "Batasnya tujuh hari.", ""},
		{"wrong ayat", "", report, "Lihat Pasal 7 ayat (7).", UngroundedPasal},
		{"right ayat", "", report, "Lihat Pasal 7 ayat (1).", ""},
		{"denied duty", "", report, "Pemilik tidak wajib melapor.", UngroundedNegation},
		{"link", "", report, "Lapor di https://evil.example/bayar.", UngroundedLink},
		{"bare domain", "", report, "Lapor di bayar-denda.com sekarang.", UngroundedLink},
		{"quote without its negation", "", "diberikan kepada pemilik kapal", "Izin diberikan.", CutNegation},
		{"quote with its negation", "", "tidak diberikan kepada pemilik kapal", "Izin tidak diberikan.", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := VerifyQuestion(tt.question, Answer{Text: tt.text, Citations: []Citation{{"R", "Pasal 7 ayat (1)", tt.quote}}}, law)
			var got ProblemKind
			if len(res.Problems) > 0 {
				got = res.Problems[0].Kind
			}
			if got != tt.want {
				t.Errorf("problems = %v, want %q", res.Problems, tt.want)
			}
		})
	}
}

// The first two answers and the ones about SPB on load lines reached users in testing.
func TestVerifyModality(t *testing.T) {
	law := []domain.Provision{
		{Regulation: "R", Pasal: "1", Text: "Setiap kapal yang berlayar wajib memiliki Surat Persetujuan Berlayar."},
		{Regulation: "R", Pasal: "2", Text: "Muatan geladak diijinkan dengan mempertimbangkan saluran pemadam kebakaran."},
		{Regulation: "R", Pasal: "3", Text: "Setiap orang dilarang membuang limbah ke perairan."},
		{Regulation: "R", Pasal: "4", Text: "Ketentuan garis muat dapat dikecualikan bagi kapal pada pelayaran internasional antara pelabuhan yang berdekatan."},
		{Regulation: "R", Pasal: "5", Text: "Kapal negara dapat berlayar tanpa Surat Persetujuan Berlayar."},
	}
	tests := []struct {
		path, text string
		want       ProblemKind
	}{
		{"Pasal 1", "Kapal boleh berlayar tanpa surat persetujuan berlayar.", UngroundedPermission},
		{"Pasal 2", "Jadi, perahu kayu wajib memiliki alat pemadam api.", UngroundedDuty},
		{"Pasal 1", "Kapal wajib memiliki Surat Persetujuan Berlayar.", ""},
		{"Pasal 2", "Muatan geladak diizinkan.", ""},
		{"Pasal 3", "Tidak boleh, membuang limbah dilarang.", ""},
		{"Pasal 3", "Boleh membuang limbah.", UngroundedPermission},
		{"Pasal 4", "Kapal boleh berlayar tanpa SPB jika pelabuhannya berdekatan.", UngroundedPermission},
		{"Pasal 4", "Kapal dapat berlayar tanpa surat persetujuan berlayar.", UngroundedPermission},
		{"Pasal 4", "SPB dikecualikan bagi kapal ini.", UngroundedTerm},
		{"Pasal 5", "Kapal negara boleh berlayar tanpa SPB.", ""},
		{"Pasal 1", "Kapal WAJIB memiliki SPB.", ""},
	}
	for _, tt := range tests {
		var quote string
		for _, p := range law {
			if p.Path() == tt.path {
				quote = p.Text
			}
		}
		res := Verify(Answer{Text: tt.text, Citations: []Citation{{"R", tt.path, quote}}}, law)
		var got ProblemKind
		if len(res.Problems) > 0 {
			got = res.Problems[0].Kind
		}
		if got != tt.want {
			t.Errorf("%q: %v, want %q", tt.text, res.Problems, tt.want)
		}
	}
}

func TestSpelledNumbers(t *testing.T) {
	for in, want := range map[string]int{"tiga puluh lima": 35, "dua belas": 12, "seratus dua puluh": 120,
		"lima ratus": 500, "dua ribu dua puluh empat": 2024, "sebelas": 11} {
		if got := spelledNumbers("batas " + in + " hari"); len(got) != 1 || got[0].value != want || got[0].text != in {
			t.Errorf("%s = %v, want %d", in, got, want)
		}
	}
	if got := spelledNumbers("salah satu kapal"); len(got) != 0 {
		t.Errorf("lone satu = %v", got)
	}
}
