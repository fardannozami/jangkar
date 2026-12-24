package parser

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/fardannozami/jangkar/internal/domain"
)

// num matches an article number as OCR may render it: "2O2", "25L", "8 1".
const num = `[0-9OIlLr](?: ?[0-9OIlLr])*[A-Z]?`

var (
	reAmendPasal = regexp.MustCompile(`^Pasal (I{1,3}|IV)$`)
	reAmendIntro = regexp.MustCompile(`^Beberapa ketentuan dalam .* diubah sebagai berikut:$`)
	reTarget     = regexp.MustCompile(`^Pas ?a[l1L] ?(` + num + `)$`)
	reItem       = regexp.MustCompile(`^([0-9IlLrO](?: ?[0-9IlLrO])?) ?\.? (Ketentuan|Di ?antara|Judul|Penjelasan|` +
		`Setelah|Sebelum|Mengubah|Menghapus|Menambah\w*|Pasal|Bagian|Paragraf|BAB|Lampiran|Nama|Frasa|Frase|Kata|Ayat)\b`)

	reVerb     = regexp.MustCompile(`(?i)\b(diubah|diganti|dihapus|disisipkan|ditambah\w*|menambahkan|mengubah|menghapus|dicabut|mencabut|disempurnakan|diperbaiki|direvisi)\b`)
	rePasalRef = regexp.MustCompile(`Pas ?a[l1L] ?(` + num + `)\b`)
	reAyatRef  = regexp.MustCompile(`ayat ?\( ?(\d+) ?([a-z]?)(\)?)`)
	rePart     = regexp.MustCompile(`\b(huruf|angka|frasa|frase|kata) `)
	reAyatList = regexp.MustCompile(`(ayat ?\( ?\d+ ?[a-z]? ?\)(?: ?, ?dan| ?,| dan| sampai dengan| s\.d\.)) ?\(`)
	// Insertions, headings and elucidations leave every existing article as it is.
	reHarmless = regexp.MustCompile(`(?i)\b(disisipkan|ditambah\w*|menambahkan)\b|^(\S+ ?\.? )?(judul|penjelasan)\b`)
	// The sentence above the numbered items: "UU Nomor 17 Tahun 2008 ... diubah sebagai berikut:".
	reIntro = regexp.MustCompile(`^(Beberapa ketentuan|Undang|Peraturan|Keputusan)\b.*\bdiubah sebagai berikut ?:$`)
	reRange = regexp.MustCompile(`^ ?(sampai dengan|s\.d\.) ?(ayat|Pas ?a[l1L])? ?$`)
)

// canonical undoes digit confusions: "23O" → "230", "25lA" → "251A".
func canonical(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	return strings.NewReplacer("O", "0", "I", "1", "l", "1", "L", "1", "r", "1").Replace(s)
}

// fixB reads "268" as "26B" when it directly follows "26A".
func fixB(id, prev string) string {
	if base, ok := strings.CutSuffix(id, "8"); ok && base != "" && prev == base+"A" {
		return base + "B"
	}
	return id
}

func pasalRefs(s string) []string {
	var out []string
	prev, prevEnd := "", 0
	for _, m := range rePasalRef.FindAllStringSubmatchIndex(s, -1) {
		id := fixB(canonical(s[m[2]:m[3]]), prev)
		if prev != "" && reRange.MatchString(s[prevEnd:m[0]]) {
			out = append(out, between(prev, id)...)
		}
		out = append(out, id)
		prev, prevEnd = id, m[1]
	}
	return out
}

func ayatRefs(s string) []string {
	// "ayat (1), (2) dan (3)" → "ayat (1), ayat (2) dan ayat (3)"
	for next := reAyatList.ReplaceAllString(s, "$1 ayat ("); next != s; next = reAyatList.ReplaceAllString(s, "$1 ayat (") {
		s = next
	}
	var out []string
	prev, prevEnd := "", 0
	for _, m := range reAyatRef.FindAllStringSubmatchIndex(s, -1) {
		n := s[m[2]:m[3]]
		if m[6] == m[7] && len(n) > 1 { // "(21" is "(2)" with a misread bracket
			n = strings.TrimSuffix(n, "1")
		}
		id := n + s[m[4]:m[5]]
		if prev != "" && reRange.MatchString(s[prevEnd:m[0]]) {
			out = append(out, between(prev, id)...)
		}
		out = append(out, id)
		prev, prevEnd = id, m[1]
	}
	return out
}

// between lists the whole numbers strictly between two references.
func between(from, to string) []string {
	a, errA := strconv.Atoi(from)
	b, errB := strconv.Atoi(to)
	if errA != nil || errB != nil {
		return nil
	}
	var out []string
	for n := a + 1; n < b; n++ {
		out = append(out, strconv.Itoa(n))
	}
	return out
}

// parseChanges reads what an amending instruction supersedes, for example
// "Ketentuan ayat (1) Pasal 223 diubah dan ayat (2) dihapus, sehingga ...".
// Insertions, renamed headings and changed elucidations supersede no article.
func parseChanges(instruction string) []domain.PasalChange {
	head, tail, _ := strings.Cut(instruction, "sehingga")
	if head, _, ok := strings.Cut(head, "berbunyi"); ok {
		return parseClauses(head, instruction)
	}
	return parseClauses(head, tail)
}

func parseClauses(head, context string) []domain.PasalChange {
	var out []domain.PasalChange
	add := func(c domain.PasalChange) {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	all := pasalRefs(head)
	if len(all) == 0 {
		all = pasalRefs(context)
	}

	last := ""
	start := 0
	for _, m := range reVerb.FindAllStringIndex(head, -1) {
		clause, verb := head[start:m[0]], strings.ToLower(head[m[0]:m[1]])
		start = m[1]
		if verb == "mengubah" || verb == "menghapus" || verb == "mencabut" { // active voice: object follows
			clause = head[m[1]:]
			if next := reVerb.FindStringIndex(clause); next != nil {
				clause = clause[:next[0]]
			}
		}
		pasals := pasalRefs(clause)
		if len(pasals) > 0 {
			last = pasals[len(pasals)-1]
		}
		if strings.HasPrefix(verb, "di") && (strings.HasPrefix(verb, "disisip") || strings.HasPrefix(verb, "ditambah")) ||
			verb == "menambahkan" {
			continue
		}
		subject := strings.ToLower(clause)
		if strings.Contains(subject, "penjelasan") ||
			strings.Contains(subject, "judul") && !strings.Contains(subject, "ketentuan") {
			continue
		}

		tipe := domain.Mengubah
		if (verb == "dihapus" || verb == "menghapus" || verb == "dicabut" || verb == "mencabut") && !rePart.MatchString(clause) {
			tipe = domain.Mencabut
		}
		ayats := ayatRefs(clause)
		if len(pasals) == 0 {
			switch {
			case last != "":
				pasals = []string{last}
			case len(all) > 0:
				pasals = all[:1]
			}
		}
		// Several articles with ayat in one clause are ambiguous: supersede
		// the whole articles rather than guess (fail closed).
		if len(ayats) == 0 || len(pasals) > 1 {
			if len(ayats) > 0 {
				tipe = domain.Mengubah
			}
			for _, p := range pasals {
				add(domain.PasalChange{Pasal: p, Tipe: tipe})
			}
			continue
		}
		for _, p := range pasals {
			for _, a := range ayats {
				add(domain.PasalChange{Pasal: p, Ayat: a, Tipe: tipe})
			}
		}
	}
	return out
}
