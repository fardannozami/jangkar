package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Provision is the smallest citable unit of a regulation: a pasal, or one
// ayat inside a pasal. Retrieval, citation and evaluation all work on it.
//
// Amending regulations wrap the articles they change in "Pasal I", numbered by
// angka. There Pasal is "I", Angka is the item number and TargetPasal is the
// article of the amended regulation that the item rewrites or inserts.
type Provision struct {
	Regulation  string `json:"regulation"` // e.g. "KM 65 Tahun 2009"
	Bab         string `json:"bab,omitempty"`
	Bagian      string `json:"bagian,omitempty"`
	Paragraf    string `json:"paragraf,omitempty"`
	Pasal       string `json:"pasal"`                  // "12", "12A" or, when amending, "I"
	Angka       string `json:"angka,omitempty"`        // "3" in "Pasal I angka 3"
	TargetPasal string `json:"target_pasal,omitempty"` // "5" in "Pasal I angka 3 (Pasal 5 ...)"
	Ayat        string `json:"ayat,omitempty"`         // "3", empty when the pasal has no ayat
	Text        string `json:"text"`
}

// Path renders the citation form used in answers: "Pasal 12 ayat (3)", or
// "Pasal I angka 3 (Pasal 12 ayat (3))" for an article rewritten by an amendment.
func (p Provision) Path() string {
	ayat := ""
	if p.Ayat != "" {
		ayat = fmt.Sprintf(" ayat (%s)", p.Ayat)
	}
	path := "Pasal " + p.Pasal
	if p.Angka != "" {
		path += " angka " + p.Angka
	}
	if p.TargetPasal != "" {
		return fmt.Sprintf("%s (Pasal %s%s)", path, p.TargetPasal, ayat)
	}
	return path + ayat
}

// AmendmentType is the legal effect of one regulation on another.
type AmendmentType string

const (
	Mengubah AmendmentType = "mengubah"
	Mencabut AmendmentType = "mencabut"
)

// PasalChange is one item of an amending "Pasal I": it says which article of
// the amended regulation is no longer valid in its original wording. Ayat is
// set only when the item changes a single ayat. Inserting a new article
// ("disisipkan") supersedes nothing and is not reported.
type PasalChange struct {
	Pasal string        `json:"pasal"`
	Ayat  string        `json:"ayat,omitempty"`
	Tipe  AmendmentType `json:"tipe"`
}

// RegulationID is the natural key of a regulation.
type RegulationID struct {
	Jenis string // "KM"
	Nomor string // "65"
	Tahun int    // 2009
}

func (r RegulationID) String() string {
	return fmt.Sprintf("%s %s Tahun %d", r.Jenis, r.Nomor, r.Tahun)
}

var reRegulation = regexp.MustCompile(`(?i)^(\S.*?)\s+(?:nomor\s+)?(\S+)\s+tahun\s+(\d{4})$`)

// ParseRegulationID reads the short form, e.g. "KM 65 Tahun 2009".
func ParseRegulationID(s string) (RegulationID, error) {
	m := reRegulation.FindStringSubmatch(strings.Join(strings.Fields(s), " "))
	if m == nil {
		return RegulationID{}, fmt.Errorf(`invalid regulation %q, want e.g. "KM 65 Tahun 2009"`, s)
	}
	tahun, err := strconv.Atoi(m[3])
	if err != nil {
		return RegulationID{}, err
	}
	return RegulationID{Jenis: strings.ToUpper(m[1]), Nomor: m[2], Tahun: tahun}, nil
}
