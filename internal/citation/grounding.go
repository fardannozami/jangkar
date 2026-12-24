package citation

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	reNumber = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
	rePasal  = regexp.MustCompile(`\bpasal \d+[a-z]?\b(?: ayat \(\d+[a-z]?\))?`)
	reAyat   = regexp.MustCompile(`\bayat \(\d+[a-z]?\)`)
	reLink   = regexp.MustCompile(`https?://\S+|\bwww\.\S+|@\w+|\b[a-z0-9-]+\.(?:com|net|org|info|id|io|me|xyz|top|link)\b\S*`)

	reDuty          = regexp.MustCompile(`\b(wajib|harus|diwajibkan|diharuskan|mewajibkan|mengharuskan|berkewajiban)\b`)
	reDutyLaw       = regexp.MustCompile(`\b(wajib|harus|diwajibkan|diharuskan|mewajibkan|mengharuskan|kewajiban\w*|berkewajiban|dilarang|bertanggung jawab|paling (sedikit|lama|lambat|banyak|kurang))\b`)
	reForbidden     = regexp.MustCompile(`\btidak (boleh|diperbolehkan|di[iz]+[ij]*inkan)\b`)
	rePermission    = regexp.MustCompile(`\b(boleh|diperbolehkan|dibolehkan|di[iz]+[ij]*inkan)\b`)
	rePermissionLaw = regexp.MustCompile(`\b(dapat|boleh|diperbolehkan|dibolehkan|di[iz]+[ij]*inkan|berhak|berwenang|kecuali|dikecualikan|dibebaskan|tidak dilarang)\b`)
	// "boleh/dapat ... tanpa X": the first two words of X.
	reAllowedWithout = regexp.MustCompile(`\b(?:boleh|dapat|bisa|diperbolehkan|dibolehkan|di[iz]+[ij]*inkan)\b[^.]*?\btanpa ([\p{L}\p{N}]+(?: [\p{L}\p{N}]+)?)`)
	reAcronym        = regexp.MustCompile(`\b[A-Z]{3,}\b`)
	reWithout        = regexp.MustCompile(`\btanpa\b`)
	reWithoutLaw     = regexp.MustCompile(`\b(tanpa|tidak|kecuali|dikecualikan|dibebaskan)\b`)

	reNoDuty     = regexp.MustCompile(`\btidak (wajib|harus|perlu|diwajibkan|diharuskan)\b`)
	reNoDutyLaw  = regexp.MustCompile(`\b(tidak (wajib|harus|perlu|diwajibkan|diharuskan|berlaku|termasuk)|dikecualikan|pengecualian|kecuali|dibebaskan)\b`)
	reNegatedEnd = regexp.MustCompile(`\b(tidak|bukan|belum|tanpa|jangan|kecuali|dilarang) $`)
)

// acronyms gives the wording the law uses for abbreviations people write instead.
var acronyms = map[string]string{
	"spb": "persetujuan berlayar", "knkt": "komite nasional keselamatan transportasi",
	"abk": "awak kapal", "kuhp": "kitab undang-undang hukum pidana",
	"wni": "warga negara indonesia", "nkri": "negara kesatuan republik indonesia",
}

// emphasis lists ordinary words a model may write in capitals.
var emphasis = map[string]bool{"tidak": true, "wajib": true, "harus": true, "boleh": true,
	"dilarang": true, "dan": true, "atau": true, "hanya": true}

// ungroundedTerms lists abbreviations in text (not normalised) that the evidence
// contains neither literally nor written out: an answer about "SPB" cannot rest
// on a provision about load lines.
func ungroundedTerms(text, evidence string) []Problem {
	var out []Problem
	for _, a := range reAcronym.FindAllString(text, -1) {
		if w := strings.ToLower(a); !emphasis[w] && !mentions(evidence, w) {
			out = append(out, Problem{Kind: UngroundedTerm, Detail: a})
		}
	}
	return out
}

func mentions(evidence, word string) bool {
	return containsWords(evidence, word) || containsWords(evidence, acronyms[word])
}

// grounding lists statements in text that the evidence does not contain. Both
// are normalised. It cannot prove that the text is right; it catches mistakes
// that code can recognise with certainty.
func grounding(question, text, evidence, quotes string) []Problem {
	var out []Problem
	add := func(kind ProblemKind, detail string) {
		out = append(out, Problem{Kind: kind, Detail: detail})
	}

	known := map[string]bool{}
	for _, n := range reNumber.FindAllString(evidence, -1) {
		known[n] = true
	}
	for _, w := range spelledNumbers(evidence) {
		known[strconv.Itoa(w.value)] = true
	}
	// Ship sizes in the question describe the asker's ship, so an answer may
	// repeat them. Any other figure in a question may be the very thing the
	// asker got wrong ("Benarkah batasnya 30 hari?").
	sizes := map[string]bool{}
	for _, at := range reNumber.FindAllStringIndex(question, -1) {
		if isShipSize(question, at) {
			sizes[question[at[0]:at[1]]] = true
		}
	}
	for _, at := range reNumber.FindAllStringIndex(text, -1) {
		if n := text[at[0]:at[1]]; !known[n] && !(sizes[n] && isShipSize(text, at)) {
			add(UngroundedNumber, n)
		}
	}
	for _, w := range spelledNumbers(text) {
		if !known[strconv.Itoa(w.value)] && !containsWords(evidence, w.text) {
			add(UngroundedNumber, w.text)
		}
	}

	for _, ref := range append(rePasal.FindAllString(text, -1), reAyat.FindAllString(text, -1)...) {
		if !containsWords(evidence, ref) {
			add(UngroundedPasal, ref)
		}
	}
	for _, link := range reLink.FindAllString(text, -1) {
		if !strings.Contains(evidence, link) {
			add(UngroundedLink, link)
		}
	}
	// What the law demands or allows must be visible in the quotes themselves,
	// not just somewhere in the provision: a wrong "wajib" is the worst mistake.
	if m := reDuty.FindString(text); m != "" && !reDutyLaw.MatchString(quotes) {
		add(UngroundedDuty, m)
	}
	if m := rePermission.FindString(reForbidden.ReplaceAllString(text, "")); m != "" && !rePermissionLaw.MatchString(quotes) {
		add(UngroundedPermission, m)
	}
	if reWithout.MatchString(text) && !reWithoutLaw.MatchString(quotes) {
		add(UngroundedPermission, "tanpa")
	}
	for _, m := range reAllowedWithout.FindAllStringSubmatch(text, -1) {
		for _, w := range strings.Fields(m[1]) {
			if !mentions(evidence, w) {
				add(UngroundedPermission, "tanpa "+m[1])
				break
			}
		}
	}
	if m := reNoDuty.FindString(text); m != "" && !reNoDutyLaw.MatchString(evidence) {
		add(UngroundedNegation, m)
	}
	return out
}

// isShipSize reports whether the number at the given position reads "30 GT",
// "GT 30" or "panjang 30 meter".
func isShipSize(s string, at []int) bool {
	before, after := strings.TrimRight(s[:at[0]], " "), strings.TrimLeft(s[at[1]:], " ")
	return strings.HasPrefix(after, "gt") || strings.HasSuffix(before, "gt") ||
		strings.HasPrefix(after, "meter") && strings.HasSuffix(before, "panjang")
}

type spelled struct {
	text  string
	value int
}

var units = map[string]int{"satu": 1, "dua": 2, "tiga": 3, "empat": 4, "lima": 5, "enam": 6, "tujuh": 7,
	"delapan": 8, "sembilan": 9, "sepuluh": 10, "sebelas": 11, "seratus": 100, "seribu": 1000}

// spelledNumbers finds numbers written as words below one million. A lone
// "satu" is skipped: it is usually an article ("salah satu", "satu kapal").
func spelledNumbers(s string) []spelled {
	var out []spelled
	var run []string
	total, part, last := 0, 0, 0
	flush := func() {
		if text := strings.Join(run, " "); text != "" && text != "satu" {
			out = append(out, spelled{text, total + part + last})
		}
		run, total, part, last = nil, 0, 0, 0
	}
	for _, w := range reWord.FindAllString(s, -1) {
		if v, ok := units[w]; ok {
			if last != 0 || w == "seribu" && part != 0 { // "dua tiga" are two numbers
				flush()
			}
			switch {
			case v >= 1000:
				total = v
			case v >= 100:
				part = v
			default:
				last = v
			}
			run = append(run, w)
			continue
		}
		scale := map[string]int{"belas": 0, "puluh": 10, "ratus": 100, "ribu": 1000}
		mul, ok := scale[w]
		if !ok || len(run) == 0 {
			flush()
			continue
		}
		switch w {
		case "belas":
			part += 10 + last
		case "ribu":
			total = (part + last) * mul
			part = 0
		default:
			part += last * mul
		}
		last = 0
		run = append(run, w)
	}
	flush()
	return out
}

var reWord = regexp.MustCompile(`[\p{L}\p{N}]+`)
