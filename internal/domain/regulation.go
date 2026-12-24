package domain

// Regulation is the metadata of one document.
type Regulation struct {
	ID              RegulationID
	Judul           string
	URLSumber       string
	Status          string  // berlaku, diubah, dicabut, unknown
	StatusCheckedAt *string // YYYY-MM-DD, nil when never checked
}

// Relation says that one regulation as a whole changes or revokes another.
type Relation struct {
	Regulation string
	Tipe       AmendmentType
}

// Amendment is what one regulation does to another. Changes lists the articles
// that lose their original wording.
type Amendment struct {
	Tipe    AmendmentType
	Changes []PasalChange
}

// RegulationInfo is a regulation as listed to users.
type RegulationInfo struct {
	Regulation
	Citable    bool
	Provisions int
	AmendedBy  []Relation // regulations that change this one
	Amends     []Relation // regulations this one changes
}

// Chunk is one retrieval unit of a provision.
type Chunk struct {
	Text      string
	Embedding []float32
}

// Candidate is a retrieved provision that may be cited.
type Candidate struct {
	ID        int64
	Provision Provision // Text is the full provision
	Excerpt   string    // the best matching chunk
	Meta      Regulation
	AmendedBy []Relation
	Score     float64 // reranker score, or fusion score without a reranker
}
