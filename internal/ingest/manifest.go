// Package ingest loads regulations into the database: text extraction, parsing,
// chunking, embedding and the amendment graph.
package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fardannozami/jangkar/internal/domain"
	"github.com/fardannozami/jangkar/internal/parser"
)

// Entry describes one regulation in corpus/manifest.json.
type Entry struct {
	Regulation      string  `json:"regulation"`
	Judul           string  `json:"judul"`
	URLSumber       string  `json:"url_sumber"`
	Status          string  `json:"status"`
	StatusCheckedAt *string `json:"status_checked_at"`
	File            string  `json:"file"` // .txt or .pdf, relative to the manifest
	SHA256          string  `json:"sha256,omitempty"`
	Amends          []struct {
		Regulation string `json:"regulation"`
		Tipe       string `json:"tipe"`
		// Changes overrides the changes found by the parser for this target. Use
		// it when articles are changed or revoked outside a "Pasal I".
		Changes []domain.PasalChange `json:"changes,omitempty"`
	} `json:"amends"`
}

// Document is a parsed manifest entry.
type Document struct {
	Meta       domain.Regulation
	Amends     map[domain.RegulationID]domain.Amendment
	Provisions []domain.Provision
	Changes    []domain.PasalChange // found by the parser
}

// LoadManifest reads and parses every document, and fails on the first problem
// before anything is written to the database.
func LoadManifest(ctx context.Context, path string) ([]Document, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	if len(entries) == 0 {
		return nil, fmt.Errorf("%s: the manifest is empty", path)
	}

	known := map[domain.RegulationID]bool{}
	docs := make([]Document, 0, len(entries))
	for _, e := range entries {
		d, err := load(ctx, filepath.Dir(path), e)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, e.Regulation, err)
		}
		if known[d.Meta.ID] {
			return nil, fmt.Errorf("%s: %s is listed twice", path, d.Meta.ID)
		}
		known[d.Meta.ID] = true
		docs = append(docs, d)
	}
	for _, d := range docs {
		for target, a := range d.Amends {
			if !known[target] {
				return nil, fmt.Errorf("%s: %s amends %s, which is not in the manifest", path, d.Meta.ID, target)
			}
			checkTargets(docs, target, a.Changes)
		}
	}
	return docs, nil
}

// checkTargets warns about changed articles that do not exist. A typo there would
// silently leave the outdated wording citable.
func checkTargets(docs []Document, target domain.RegulationID, changes []domain.PasalChange) {
	for _, d := range docs {
		if d.Meta.ID != target {
			continue
		}
		for _, c := range changes {
			if !slices.ContainsFunc(d.Provisions, func(p domain.Provision) bool {
				return p.Pasal == c.Pasal && (c.Ayat == "" || p.Ayat == "" || p.Ayat == c.Ayat)
			}) {
				// Not fatal: a later amendment may change an article that an
				// earlier one inserted, which the base text does not have.
				slog.Warn("changed article not found in the amended regulation",
					"target", target.String(), "pasal", c.Pasal, "ayat", c.Ayat)
			}
		}
	}
}

func load(ctx context.Context, dir string, e Entry) (Document, error) {
	id, err := domain.ParseRegulationID(e.Regulation)
	if err != nil {
		return Document{}, err
	}
	if e.Judul == "" {
		return Document{}, fmt.Errorf("judul is empty")
	}
	if u, err := url.Parse(e.URLSumber); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return Document{}, fmt.Errorf("url_sumber %q is not an http(s) URL", e.URLSumber)
	}
	switch e.Status {
	case "berlaku", "diubah", "dicabut":
		// A status is a legal claim, so it needs the date somebody checked it.
		if e.StatusCheckedAt == nil {
			return Document{}, fmt.Errorf("status %q needs status_checked_at", e.Status)
		}
	case "", "unknown":
		e.Status = "unknown"
	default:
		return Document{}, fmt.Errorf("invalid status %q", e.Status)
	}
	if e.StatusCheckedAt != nil {
		if _, err := time.Parse(time.DateOnly, *e.StatusCheckedAt); err != nil {
			return Document{}, fmt.Errorf("status_checked_at: %w", err)
		}
	}

	d := Document{
		Meta: domain.Regulation{ID: id, Judul: e.Judul, URLSumber: e.URLSumber,
			Status: e.Status, StatusCheckedAt: e.StatusCheckedAt},
		Amends: map[domain.RegulationID]domain.Amendment{},
	}
	for _, a := range e.Amends {
		target, err := domain.ParseRegulationID(a.Regulation)
		if err != nil {
			return Document{}, err
		}
		tipe := domain.AmendmentType(a.Tipe)
		if tipe != domain.Mengubah && tipe != domain.Mencabut {
			return Document{}, fmt.Errorf("amends %s: invalid tipe %q", target, a.Tipe)
		}
		if target == id {
			return Document{}, fmt.Errorf("amends itself")
		}
		if _, dup := d.Amends[target]; dup {
			return Document{}, fmt.Errorf("amends %s twice", target)
		}
		for _, c := range a.Changes {
			if tipe != domain.Mengubah {
				return Document{}, fmt.Errorf("amends %s: changes need tipe %q", target, domain.Mengubah)
			}
			if c.Pasal == "" || (c.Tipe != domain.Mengubah && c.Tipe != domain.Mencabut) {
				return Document{}, fmt.Errorf("amends %s: invalid change %+v", target, c)
			}
		}
		d.Amends[target] = domain.Amendment{Tipe: tipe, Changes: a.Changes}
	}

	if !filepath.IsLocal(e.File) {
		return Document{}, fmt.Errorf("file %q is outside the manifest directory", e.File)
	}
	text, err := readText(ctx, filepath.Join(dir, e.File), e.SHA256)
	if err != nil {
		return Document{}, err
	}
	parsed, err := parser.ParseDocument(bytes.NewReader(text), id.String())
	if err != nil {
		return Document{}, err
	}
	if len(parsed.Provisions) == 0 {
		return Document{}, fmt.Errorf("no provisions found in %s (scanned PDFs need OCR first)", e.File)
	}
	d.Provisions, d.Changes = parsed.Provisions, parsed.Changes
	for target, a := range d.Amends {
		if a.Tipe == domain.Mengubah && a.Changes == nil {
			// Guessing here would leave outdated wording citable.
			if len(parsed.Unclear) > 0 {
				return Document{}, fmt.Errorf("list the articles changed in %s in \"changes\"; not understood: %q", target, parsed.Unclear)
			}
			if len(d.Changes) == 0 {
				return Document{}, fmt.Errorf("no changed articles found for %s, list them in \"changes\"", target)
			}
			a.Changes = d.Changes
			d.Amends[target] = a
		}
	}
	return d, nil
}

// readText returns the regulation text, extracting it when the file is a PDF.
func readText(ctx context.Context, path, wantSHA string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(raw); wantSHA != "" && !strings.EqualFold(hex.EncodeToString(sum[:]), wantSHA) {
		return nil, fmt.Errorf("%s: sha256 mismatch, the file changed since the manifest was written", path)
	}
	if !strings.EqualFold(filepath.Ext(path), ".pdf") {
		return raw, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", "-", "-")
	cmd.Stdin = bytes.NewReader(raw)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg, _ := io.ReadAll(io.LimitReader(&stderr, 500))
		return nil, fmt.Errorf("pdftotext: %w: %s", err, bytes.TrimSpace(msg))
	}
	return out, nil
}
