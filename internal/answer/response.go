package answer

// Response is the public answer format, documented in docs/api.md.
type Response struct {
	Refused       bool             `json:"refused"`
	RefusalReason string           `json:"refusal_reason"`
	Text          string           `json:"text"`
	Citations     []CitedProvision `json:"citations"`
	// Related holds the closest provisions, without a claim that they answer the
	// question. Only refusals have them.
	Related   []CitedProvision `json:"related"`
	Model     string           `json:"model"`
	LatencyMS int64            `json:"latency_ms"`
}

const (
	// ReasonNotFound: the corpus does not answer the question.
	ReasonNotFound = "not_found"
	// ReasonUnverified: the model answered, but its citations did not verify.
	ReasonUnverified = "unverified"
)

// CitedProvision is a verified citation plus what a reader needs to check it.
type CitedProvision struct {
	Regulation      string      `json:"regulation"`
	Path            string      `json:"path"`
	Quote           string      `json:"quote,omitempty"` // empty in Related
	ProvisionText   string      `json:"provision_text"`
	Bab             string      `json:"bab"`
	Judul           string      `json:"judul"`
	Status          string      `json:"status"`
	StatusCheckedAt *string     `json:"status_checked_at"`
	URLSumber       string      `json:"url_sumber"`
	AmendedBy       []Amendment `json:"amended_by"`
}

// Amendment names a regulation that changes or revokes another one.
type Amendment struct {
	Regulation string `json:"regulation"`
	Tipe       string `json:"tipe"`
}
