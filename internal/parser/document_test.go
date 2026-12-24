package parser

import (
	"slices"
	"strings"
	"testing"

	"github.com/fardannozami/jangkar/internal/domain"
)

// parse returns the document as "path: text" lines and checks that paths are unique.
func parse(t *testing.T, in string) ([]string, Document) {
	t.Helper()
	doc, err := ParseDocument(strings.NewReader(in), "X 1 Tahun 2024")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	seen := map[string]bool{}
	for _, p := range doc.Provisions {
		if seen[p.Path()] {
			t.Errorf("%s is not unique", p.Path())
		}
		seen[p.Path()] = true
		got = append(got, p.Path()+": "+p.Text)
	}
	return got, doc
}

func equal[T comparable](t *testing.T, got, want []T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got:\n")
		for _, g := range got {
			t.Errorf("  %+v", g)
		}
		t.Errorf("want:\n")
		for _, w := range want {
			t.Errorf("  %+v", w)
		}
	}
}

func TestParseBody(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want []string
	}{
		"catchwords, page numbers and letterheads between pages": {
			in: "Pasal 1\n(1) Kapal wajib diukur.\n" +
				"                                             (2) Pengukuran. .\n\nSK No 176405 A\n" +
				"\f            REPUEL|K INDONESIA\n                -42L-\n" +
				"(21 Pengukuran dilakukan oleh ahli ukur\n                                        kapal . . .\n" +
				"\f            PRESIDEN\n      REPUBLIK INDONESIA\n              - 3 -\n" +
				"kapal yang ditunjuk.\n",
			want: []string{
				"Pasal 1 ayat (1): Kapal wajib diukur.",
				"Pasal 1 ayat (2): Pengukuran dilakukan oleh ahli ukur kapal yang ditunjuk.",
			},
		},
		"wrapped references are not headings": {
			in: "Pasal 1\n(1) Sertifikat sebagaimana dimaksud dalam\nPasal 5 berlaku.\n" +
				"(2) Ketentuan pada ayat (1) dan ayat\n(2) berlaku.\nPasal 2\nCukup jelas.\n",
			want: []string{
				"Pasal 1 ayat (1): Sertifikat sebagaimana dimaksud dalam Pasal 5 berlaku.",
				"Pasal 1 ayat (2): Ketentuan pada ayat (1) dan ayat (2) berlaku.",
				"Pasal 2: Cukup jelas.",
			},
		},
		"words wrapped at a hyphen": {
			in: "Pasal 1\nSesuai peraturan perundang-\nundangan, intra-\ndan antarmoda.\n",
			want: []string{
				"Pasal 1: Sesuai peraturan perundang-undangan, intra- dan antarmoda.",
			},
		},
		// PM 45 Tahun 2021 really has two articles numbered 26.
		"an article number used twice keeps both texts": {
			in: "Pasal 1\nSatu.\nPasal 2\nDua.\nPasal 2\nDua lagi.\nPasal 3\nTiga.\n",
			want: []string{
				"Pasal 1: Satu.", "Pasal 2: Dua.\nDua lagi.", "Pasal 3: Tiga.",
			},
		},
		"signature and elucidation are not provisions": {
			in:   "Pasal 1\nMulai berlaku.\nAgar setiap orang mengetahuinya, diumumkan.\nPENJELASAN\nPasal 1\nCukup jelas.\n",
			want: []string{"Pasal 1: Mulai berlaku."},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, _ := parse(t, tc.in)
			equal(t, got, tc.want)
		})
	}
}

func TestParseMultiLineTitles(t *testing.T) {
	_, doc := parse(t, "BAB II\nPEMERIKSAAN DAN\nSERTIFIKASI\nBagian Kesatu\nUmum\nParagraf 1\nJenis\nPasal 4\nIsi.\n"+
		"Bagian Kedua\nPengujian\nPasal 5\nIsi.\n")
	a, b := doc.Provisions[0], doc.Provisions[1]
	if a.Bab != "BAB II PEMERIKSAAN DAN SERTIFIKASI" || a.Bagian != "Bagian Kesatu Umum" || a.Paragraf != "Paragraf 1 Jenis" {
		t.Errorf("got %+v", a)
	}
	if b.Bab != a.Bab || b.Bagian != "Bagian Kedua Pengujian" || b.Paragraf != "" {
		t.Errorf("got %+v", b)
	}
}

func change(pasal, ayat string, tipe domain.AmendmentType) domain.PasalChange {
	return domain.PasalChange{Pasal: pasal, Ayat: ayat, Tipe: tipe}
}

func TestParseAmendment(t *testing.T) {
	// "Pasal 268" is how the text layer of UU 66 Tahun 2024 renders "26B".
	in := "Menimbang : a. bahwa;\nPasal I\nBeberapa ketentuan dalam Undang-Undang Nomor 17 Tahun 2008 diubah sebagai berikut:\n" +
		"1. Ketentuan Pasal 5 diubah sehingga berbunyi sebagai\nberikut:\nPasal 5\n(1) Pelayaran dikuasai oleh negara sesuai\nPasal 4.\n" +
		"(2) Pembinaan meliputi:\n1. Ketentuan teknis;\n2. pengawasan.\n" +
		"2. Di antara Pasal 26 dan Pasal 27 disisipkan 2 (dua) pasal, yakni Pasal 26A dan Pasal 26B sehingga berbunyi sebagai berikut:\n" +
		"Pasal 26A\nSisipan A.\nPasal 268\nSisipan B.\n" +
		"3. Pasal 30 dihapus.\n" +
		"Pasal II\nUndang-Undang ini mulai berlaku pada tanggal diundangkan.\n"
	got, doc := parse(t, in)
	equal(t, got, []string{
		"Pasal I: Beberapa ketentuan dalam Undang-Undang Nomor 17 Tahun 2008 diubah sebagai berikut:",
		"Pasal I angka 1: Ketentuan Pasal 5 diubah sehingga berbunyi sebagai berikut:",
		"Pasal I angka 1 (Pasal 5 ayat (1)): Pelayaran dikuasai oleh negara sesuai Pasal 4.",
		"Pasal I angka 1 (Pasal 5 ayat (2)): Pembinaan meliputi:\n1. Ketentuan teknis;\n2. pengawasan.",
		"Pasal I angka 2: Di antara Pasal 26 dan Pasal 27 disisipkan 2 (dua) pasal, yakni Pasal 26A dan Pasal 26B sehingga berbunyi sebagai berikut:",
		"Pasal I angka 2 (Pasal 26A): Sisipan A.",
		"Pasal I angka 2 (Pasal 26B): Sisipan B.",
		"Pasal I angka 3: Pasal 30 dihapus.",
		"Pasal II: Undang-Undang ini mulai berlaku pada tanggal diundangkan.",
	})
	equal(t, doc.Changes, []domain.PasalChange{
		change("5", "", domain.Mengubah), change("30", "", domain.Mencabut),
	})
}

func TestParseOmnibusArticle(t *testing.T) {
	got, doc := parse(t, "Pasal 57\nBeberapa ketentuan dalam Undang-Undang Nomor 17 Tahun 2OO8 tentang Pelayaran diubah sebagai berikut:\n"+
		"1. Ketentuan Pasal 9 diubah sehingga berbunyi sebagai berikut:\nPasal 9\nIsi baru.\n"+
		"2. Pasal lO7 dihapus.\nPasal 58\nBeberapa ketentuan dalam Undang-Undang Nomor 1 Tahun 2009 tentang Penerbangan diubah sebagai berikut:\n")
	equal(t, got, []string{
		"Pasal 57: Beberapa ketentuan dalam Undang-Undang Nomor 17 Tahun 2OO8 tentang Pelayaran diubah sebagai berikut:",
		"Pasal 57 angka 1: Ketentuan Pasal 9 diubah sehingga berbunyi sebagai berikut:",
		"Pasal 57 angka 1 (Pasal 9): Isi baru.",
		"Pasal 57 angka 2: Pasal lO7 dihapus.",
		"Pasal 58: Beberapa ketentuan dalam Undang-Undang Nomor 1 Tahun 2009 tentang Penerbangan diubah sebagai berikut:",
	})
	equal(t, doc.Changes, []domain.PasalChange{
		change("9", "", domain.Mengubah), change("107", "", domain.Mencabut),
	})
}

func TestParseChanges(t *testing.T) {
	for in, want := range map[string][]domain.PasalChange{
		"Ketentuan ayat (1) Pasal 223 diubah dan ayat (2) dihapus, sehingga berbunyi sebagai berikut:": {
			change("223", "1", domain.Mengubah), change("223", "2", domain.Mencabut),
		},
		"Ketentuan ayat (2) dan ayat (3) Pasal 44 diubah sehingga Pasal 44 berbunyi sebagai berikut:": {
			change("44", "2", domain.Mengubah), change("44", "3", domain.Mengubah),
		},
		// Removing one letter rewrites the ayat, it does not revoke it.
		"Ketentuan angka 3 huruf c ayat (2) Pasal 47 dihapus sehingga Pasal 47 berbunyi sebagai berikut:": {
			change("47", "2", domain.Mengubah),
		},
		"Pasal 276 sampai dengan Pasal 278 dihapus.": {
			change("276", "", domain.Mencabut), change("277", "", domain.Mencabut), change("278", "", domain.Mencabut),
		},
		"Ketentuan Pasal 5 ayat (1), (2) dan (3) diubah sehingga berbunyi sebagai berikut:": {
			change("5", "1", domain.Mengubah), change("5", "2", domain.Mengubah), change("5", "3", domain.Mengubah),
		},
		"Ketentuan Pasal 5 dicabut.":                                                                                    {change("5", "", domain.Mencabut)},
		"Ketentuan Pasal 5 disempurnakan, sehingga berbunyi:":                                                           {change("5", "", domain.Mengubah)},
		"Judul Pasal 5 dan ketentuan ayat (1) diubah, sehingga berbunyi:":                                               {change("5", "1", domain.Mengubah)},
		"Di antara Pasal 15 dan Pasal 16 disisipkan 1 (satu) pasal, yakni Pasal 15A sehingga berbunyi sebagai berikut:": nil,
		"Penjelasan Pasal 154 diubah sebagaimana tercantum dalam Penjelasan.":                                           nil,
		"Judul Bagian Kelima Bab V diubah sehingga berbunyi sebagai berikut:":                                           nil,
	} {
		t.Run(in, func(t *testing.T) { equal(t, parseChanges(in), want) })
	}
}
