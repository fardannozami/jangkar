# HTTP API

JSON over HTTP, same origin as the web UI. No authentication in this version.

## `POST /api/ask`

Request: `{"question": "..."}` — 3 to 500 characters.

Response `200`:

```json
{
  "refused": false,
  "refusal_reason": "",
  "text": "Setiap kapal kecil wajib dilengkapi baju penolong ...",
  "citations": [
    {
      "regulation": "KM 65 Tahun 2009",
      "path": "Pasal 2 ayat (1)",
      "quote": "wajib dilengkapi baju penolong",
      "provision_text": "Setiap Kapal Kecil wajib dilengkapi baju penolong sejumlah ...",
      "bab": "BAB II PERALATAN KESELAMATAN",
      "judul": "Standar Kapal Non Konvensi ...",
      "status": "diubah",
      "status_checked_at": "2026-12-24",
      "url_sumber": "https://peraturan.go.id/...",
      "amended_by": [{"regulation": "PM 1 Tahun 2020", "tipe": "mengubah"}]
    }
  ],
  "related": [],
  "model": "qwen3:1.7b",
  "latency_ms": 5321
}
```

- `refused: true` has empty `text` and `citations`. `refusal_reason` is `not_found`
  (the corpus does not answer this) or `unverified` (the model answered, but its
  citations failed verification twice, so the answer is withheld).
- `related` is filled only in refusals: up to 3 of the closest provisions, in the format of
  `citations` but without `quote`. They are current law shown verbatim, with no claim that
  they answer the question. It may be empty.
- `status` is `berlaku` or `diubah`; other regulations are never cited.
- `status_checked_at` may be `null`. `bab` may be empty. `amended_by` is always an array.
- `quote` occurs in `provision_text` up to case and whitespace.
- An answer can take from a few seconds to over a minute on CPU.

## `GET /api/regulations`

```json
{
  "regulations": [
    {
      "regulation": "KM 65 Tahun 2009",
      "judul": "...",
      "status": "berlaku",
      "status_checked_at": "2026-12-24",
      "citable": true,
      "url_sumber": "https://...",
      "provisions": 12,
      "amendments": [{"direction": "by", "regulation": "PM 1 Tahun 2020", "tipe": "mengubah"}]
    }
  ]
}
```

`direction` is `by` (this regulation is changed/revoked by the other one) or `to`.
`status` here may also be `dicabut` or `unknown`.

## `GET /healthz`, `GET /readyz`

Liveness, and readiness (database reachable).

## Errors

`{"error": {"code": "...", "message": "pesan dalam Bahasa Indonesia"}}` with codes
`invalid_request` (400; 404 and 405 for a wrong address or method), `payload_too_large` (413), `unsupported_media_type` (415),
`rate_limited` (429, with `Retry-After`; also when the client already has a question
running), `busy` (503, with `Retry-After`),
`unavailable` (503: database or model down), `timeout` (504), `internal` (500).
