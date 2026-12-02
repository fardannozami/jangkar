package domain

import "fmt"

// Provision is the smallest citable unit of a regulation: a pasal, or one
// ayat inside a pasal. Retrieval, citation and evaluation all work on it.
type Provision struct {
	Regulation string `json:"regulation"` // e.g. "KM 65 Tahun 2009"
	Bab        string `json:"bab,omitempty"`
	Bagian     string `json:"bagian,omitempty"`
	Paragraf   string `json:"paragraf,omitempty"`
	Pasal      string `json:"pasal"`          // "12" or "12A"
	Ayat       string `json:"ayat,omitempty"` // "3", empty when the pasal has no ayat
	Text       string `json:"text"`
}

// Path renders the citation form used in answers, e.g. "Pasal 12 ayat (3)".
func (p Provision) Path() string {
	if p.Ayat == "" {
		return fmt.Sprintf("Pasal %s", p.Pasal)
	}
	return fmt.Sprintf("Pasal %s ayat (%s)", p.Pasal, p.Ayat)
}
