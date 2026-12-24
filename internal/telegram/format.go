package telegram

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"unicode/utf16"

	"github.com/fardannozami/jangkar/internal/answer"
)

// maxMessage is Telegram's limit in UTF-16 code units, after entity parsing.
const maxMessage = 4096

// maxFullText bounds the full provision shown under a quote; longer ones are
// available through the link to the official text.
const maxFullText = 1500

const (
	disclaimer = "Jangkar adalah alat bantu pencarian, bukan nasihat hukum. Ringkasan disusun otomatis dan bisa keliru; yang menjadi pegangan adalah bunyi pasalnya. Selalu periksa naskah resmi dan konfirmasikan kepada instansi yang berwenang."

	privacy = "Pertanyaan dan jawaban dapat disimpan untuk sementara guna pemeriksaan mutu, tanpa identitas Anda. Jangan menulis data pribadi."

	msgStart = "Halo! Saya Jangkar, asisten pencarian regulasi pelayaran dalam negeri Indonesia.\n\n" +
		"Kirim pertanyaan dalam satu pesan, misalnya: Apa saja kewajiban nakhoda sebelum berlayar?\n\n" +
		"Setiap jawaban menyertakan pasal dan kutipannya. Ketik /help untuk petunjuk.\n\n" + privacy + "\n\n" + disclaimer
	msgHelp = "Cara memakai Jangkar:\n" +
		"• Di chat pribadi, langsung tulis pertanyaan Anda.\n" +
		"• Di grup, tulis /tanya diikuti pertanyaan, atau sebut nama bot ini.\n" +
		"• Satu pertanyaan per pesan, 3 sampai 500 karakter.\n" +
		"• Setiap pertanyaan dijawab terpisah; saya tidak mengingat pesan sebelumnya.\n\n" +
		"Jawaban bisa memerlukan waktu lebih dari satu menit. Jika dasar hukumnya tidak ditemukan, saya akan mengatakannya.\n\n" + privacy + "\n\n" + disclaimer
	msgUsage        = "Tulis pertanyaannya setelah perintah, misalnya: /tanya Apa kewajiban nakhoda?"
	msgUnknown      = "Perintah tidak dikenal. Ketik /help untuk petunjuk."
	msgTextOnly     = "Saya hanya bisa membaca pesan teks. Silakan tulis pertanyaan Anda."
	msgTooShort     = "Pertanyaan terlalu pendek. Tulis minimal 3 karakter."
	msgTooLong      = "Pertanyaan terlalu panjang. Batasnya 500 karakter."
	msgStillWorking = "Pertanyaan sebelumnya di chat ini masih diproses. Mohon tunggu jawabannya dulu."
	msgBusy         = "Jangkar sedang melayani banyak pertanyaan. Silakan coba lagi beberapa menit lagi."
	msgTimeout      = "Penyusunan jawaban memakan waktu terlalu lama. Silakan coba lagi atau persingkat pertanyaannya."
	msgFailed       = "Terjadi gangguan, pertanyaan belum bisa dijawab. Silakan coba lagi nanti."
	msgRestarting   = "Layanan sedang dimulai ulang. Silakan kirim ulang pertanyaan Anda sebentar lagi."
	msgNotFound     = "Jawabannya tidak ditemukan dalam regulasi yang tersedia di Jangkar. Ini tidak berarti aturannya tidak ada."
	msgUnverified   = "Jawaban ditahan karena tidak lolos pemeriksaan terhadap teks peraturan. Coba tanyakan dengan kata lain."
)

// span is a run of text with at most one style. Splitting works on spans, so
// a message never ends inside a tag or an escape sequence.
type span struct {
	text string
	tag  string // "b", "i" or empty
	href string
}

func render(r answer.Response) []span {
	if r.Refused || strings.TrimSpace(r.Text) == "" || len(r.Citations) == 0 {
		msg := msgNotFound
		// An answer without a source is never shown.
		if !r.Refused || r.RefusalReason == answer.ReasonUnverified {
			msg = msgUnverified
		}
		out := []span{{text: msg + "\n\n"}}
		if len(r.Related) > 0 {
			out = append(out, span{text: "Pasal yang paling mendekati", tag: "b"}, span{text: " (belum tentu menjawab)\n"})
			out = append(out, provisions(r.Related)...)
			out = append(out, span{text: "\n"})
		}
		return append(out, span{text: disclaimer, tag: "i"})
	}

	out := []span{{text: strings.TrimSpace(r.Text) + "\n\n"}, {text: "Dasar hukum", tag: "b"}, {text: "\n"}}
	out = append(out, provisions(r.Citations)...)
	return append(out, span{text: "\n"}, span{text: disclaimer, tag: "i"})
}

func provisions(list []answer.CitedProvision) []span {
	var out []span
	for i, c := range list {
		out = append(out,
			span{text: fmt.Sprintf("\n%d. ", i+1)},
			span{text: c.Regulation + ", " + c.Path, tag: "b"},
			span{text: "\n"})
		if q := strings.TrimSpace(c.Quote); q != "" {
			out = append(out, span{text: "“" + q + "”\n"})
		}
		// The quote may leave out a condition, so show the whole provision.
		if full := strings.TrimSpace(c.ProvisionText); full != "" && len([]rune(full)) <= maxFullText &&
			!strings.EqualFold(strings.Join(strings.Fields(full), " "), strings.Join(strings.Fields(c.Quote), " ")) {
			out = append(out, span{text: "Bunyi lengkap:\n" + full + "\n", tag: "i"})
		}
		out = append(out,
			span{text: statusLine(c) + "\n"})
		if w := warning(c); w != "" {
			out = append(out, span{text: "⚠️ " + w + "\n", tag: "b"})
		}
		if u, err := url.Parse(c.URLSumber); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
			out = append(out, span{text: "Naskah resmi", href: u.String()}, span{text: "\n"})
		}
	}
	return out
}

func statusLine(c answer.CitedProvision) string {
	status := map[string]string{"berlaku": "berlaku", "diubah": "berlaku dengan perubahan"}[c.Status]
	if status == "" {
		status = "belum diketahui"
	}
	if c.StatusCheckedAt == nil || *c.StatusCheckedAt == "" {
		return "Status: " + status + " (tanggal pemeriksaan tidak tercatat)"
	}
	return "Status: " + status + " (diperiksa " + *c.StatusCheckedAt + ")"
}

func warning(c answer.CitedProvision) string {
	var changed, revoked []string
	for _, a := range c.AmendedBy {
		if a.Tipe == "mencabut" {
			revoked = append(revoked, a.Regulation)
		} else {
			changed = append(changed, a.Regulation)
		}
	}
	var out []string
	if len(revoked) > 0 {
		out = append(out, "Dicabut, seluruhnya atau sebagian, oleh "+strings.Join(revoked, ", ")+".")
	}
	if len(changed) > 0 {
		out = append(out, "Peraturan ini telah diubah oleh "+strings.Join(changed, ", ")+".")
	} else if c.Status == "diubah" {
		out = append(out, "Peraturan ini telah diubah.")
	}
	if len(out) == 0 && c.Status != "berlaku" {
		return "Status peraturan ini belum dipastikan."
	}
	if len(out) > 0 {
		out = append(out, "Periksa bunyi terbarunya.")
	}
	return strings.Join(out, " ")
}

func units(r rune) int { return max(utf16.RuneLen(r), 1) }

func length(s string) int {
	n := 0
	for _, r := range s {
		n += units(r)
	}
	return n
}

// split cuts content into messages of at most limit UTF-16 units, preferably
// after a line, otherwise after a word.
func split(content []span, limit int) [][]span {
	var plain strings.Builder
	for i := range content {
		content[i].text = strings.ToValidUTF8(content[i].text, "\uFFFD")
		plain.WriteString(content[i].text)
	}
	rest := plain.String()

	var parts [][]span
	for {
		n := cut(rest, limit)
		var part []span
		var text strings.Builder
		for left := n; left > 0; {
			s := content[0]
			if len(s.text) > left {
				content[0].text = s.text[left:]
				s.text = s.text[:left]
			} else {
				content = content[1:]
			}
			left -= len(s.text)
			if s.text != "" {
				part = append(part, s)
				text.WriteString(s.text)
			}
			if len(content) == 0 {
				break
			}
		}
		// Telegram rejects messages without visible text.
		if strings.TrimSpace(text.String()) != "" {
			parts = append(parts, part)
		}
		if rest = rest[n:]; rest == "" {
			return parts
		}
	}
}

// cut returns how many bytes of s fit in one message.
func cut(s string, limit int) int {
	n, line, word := 0, 0, 0
	for i, r := range s {
		if n += units(r); n > limit {
			// A very early break would waste most of the message.
			if line > i/2 {
				return line
			}
			if word > 0 {
				return word
			}
			return i
		}
		switch r {
		case '\n':
			line, word = i+1, i+1
		case ' ':
			word = i + 1
		}
	}
	return len(s)
}

func toHTML(part []span) string {
	var b strings.Builder
	for _, s := range part {
		text := html.EscapeString(s.text)
		switch {
		case s.href != "":
			fmt.Fprintf(&b, `<a href="%s">%s</a>`, html.EscapeString(s.href), text)
		case s.tag != "":
			fmt.Fprintf(&b, "<%s>%s</%s>", s.tag, text, s.tag)
		default:
			b.WriteString(text)
		}
	}
	return b.String()
}
