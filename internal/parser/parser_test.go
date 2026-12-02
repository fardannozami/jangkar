package parser

import (
	"os"
	"strings"
	"testing"
)

func TestParseSample(t *testing.T) {
	f, err := os.Open("testdata/sample.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	got, err := Parse(f, "PM 99 Tahun 2099")
	if err != nil {
		t.Fatal(err)
	}

	want := []struct {
		path, bab, bagian, text string
	}{
		{
			"Pasal 1", "BAB I KETENTUAN UMUM", "",
			"Dalam Peraturan Menteri ini yang dimaksud dengan:\n" +
				"1. Kapal adalah kendaraan air dengan bentuk dan jenis tertentu.\n" +
				"2. Kapal Kecil adalah kapal dengan tonase kotor kurang dari 35 GT.",
		},
		{
			"Pasal 2 ayat (1)", "BAB II PERALATAN KESELAMATAN", "Bagian Kesatu Alat Penolong",
			"Setiap Kapal Kecil wajib dilengkapi baju penolong sejumlah penumpang dan awak kapal.",
		},
		{
			"Pasal 2 ayat (2)", "BAB II PERALATAN KESELAMATAN", "Bagian Kesatu Alat Penolong",
			"Baju penolong sebagaimana dimaksud dalam Pasal 1 harus memenuhi persyaratan:\n" +
				"a. berwarna jingga; dan\n" +
				"b. dilengkapi peluit.",
		},
		{
			"Pasal 2A", "BAB II PERALATAN KESELAMATAN", "Bagian Kesatu Alat Penolong",
			"Ketentuan lebih lanjut diatur oleh Direktur Jenderal.",
		},
	}

	if len(got) != len(want) {
		for _, p := range got {
			t.Logf("%s: %q", p.Path(), p.Text)
		}
		t.Fatalf("got %d provisions, want %d", len(got), len(want))
	}
	for i, w := range want {
		p := got[i]
		if p.Path() != w.path || p.Bab != w.bab || p.Bagian != w.bagian || p.Text != w.text {
			t.Errorf("provision %d:\n got  %s | %s | %s | %q\n want %s | %s | %s | %q",
				i, p.Path(), p.Bab, p.Bagian, p.Text, w.path, w.bab, w.bagian, w.text)
		}
		if p.Regulation != "PM 99 Tahun 2099" {
			t.Errorf("provision %d: regulation = %q", i, p.Regulation)
		}
	}
}

func TestParseIgnoresInlineCrossReference(t *testing.T) {
	// "Pasal 5" inside a sentence must not start a new provision.
	in := "Pasal 1\nsebagaimana dimaksud dalam\nPasal 5 ayat (2) berlaku.\n"
	got, err := Parse(strings.NewReader(in), "X")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Pasal != "1" {
		t.Fatalf("got %+v", got)
	}
}
