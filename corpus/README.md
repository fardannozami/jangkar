# Corpus

Seven regulations on Indonesian shipping, taken from official sources
(peraturan.go.id and BPK's peraturan.bpk.go.id). The PDFs go to `data/`, which is not
committed; the extracted text in `text/` is. `manifest.json` drives `jangkar ingest`.

All status checks below were made on **2026-12-24**. They need repeating: a status is
only as good as its date.

| Regulation | Subject | Status | Provisions |
| --- | --- | --- | --- |
| UU 17 Tahun 2008 | Pelayaran | diubah | 733 |
| UU 6 Tahun 2023, **Pasal 57 only** | Cipta Kerja, changes to UU 17/2008 | diubah | 219 |
| UU 66 Tahun 2024 | Third amendment of UU 17/2008 | berlaku | 208 |
| PM 39 Tahun 2016 | Garis muat dan pemuatan | diubah | 240 |
| PM 45 Tahun 2021 | Pengukuran kapal | berlaku | 97 |
| PM 57 Tahun 2021 | Pemeriksaan dan sertifikasi keselamatan kapal | diubah | 108 |
| PM 7 Tahun 2024 | Harmonisasi pemeriksaan dan sertifikasi | berlaku | 149 |

A provision is a pasal or one ayat. The counts are asserted in `eval/golden_test.go`.

## Status evidence

What the BPK page (`url_sumber` in the manifest) says for each regulation:

- **[UU 17/2008](https://peraturan.bpk.go.id/Details/39060/uu-no-17-tahun-2008)**:
  "Berlaku". "Diubah dengan" UU 66/2024, UU 6/2023, Perpu 2/2022, UU 11/2020.
- **[UU 6/2023](https://peraturan.bpk.go.id/Details/246523/uu-no-6-tahun-2023)**:
  "Berlaku". "Dicabut sebagian dengan" UU 27/2026, limited to "Bab IV Bagian Kesatu
  Pasal 80 huruf a dan Bagian Kedua Pasal 81" (labour). "Diubah dengan" eleven laws,
  each about another sector (police, mining, tourism, BUMN, hajj, patents,
  immigration, villages, ...) except UU 66/2024, which is in this corpus. So Pasal 57
  is in force, apart from what UU 66/2024 changed again. The two amend different
  articles of UU 17/2008.
- **[UU 66/2024](https://peraturan.bpk.go.id/Details/306526/uu-no-66-tahun-2024)**:
  "Berlaku". "Mengubah" UU 6/2023, UU 11/2020, UU 17/2008.
- **[PM 39/2016](https://peraturan.bpk.go.id/Details/103215/permenhub-no-39-tahun-2016)**:
  "Berlaku". "Dicabut sebagian dengan" PM 7/2024: Pasal 37, Pasal 44 ayat (3), Pasal 68.
- **[PM 45/2021](https://peraturan.bpk.go.id/Details/284648/permenhub-no-45-tahun-2021)**:
  "Berlaku". "Mencabut" PM 8/2013.
- **[PM 57/2021](https://peraturan.bpk.go.id/Details/284687/permenhub-no-57-tahun-2021)**:
  "Berlaku". "Dicabut sebagian dengan" PM 7/2024: Pasal 16, Pasal 20, Pasal 22.
- **[PM 7/2024](https://peraturan.bpk.go.id/Details/291118/permenhub-no-7-tahun-2024)**:
  "Berlaku".

A partly revoked regulation is recorded as `diubah`: the rest of it is still in force,
and the revoked articles are listed under `changes` in the PM 7/2024 entry.

## Superseded articles

The original wording of these UU 17/2008 articles is never cited. The new wording comes
from the amending law, e.g. `UU 6 Tahun 2023 Pasal 57 angka 38 (Pasal 163 ayat (2))`.

- By UU 6/2023: 5, 9, 13, 27, 28, 30–34, 51, 52, 59, 90, 91, 96–99, 103, 104, 106, 107,
  111, 124–127, 129, 130, 133, 155, 157–159, 163, 168–171, 197, 204, 213, 225, 243, 273,
  288–299, 307, 308, 310, 313, 314, 321, 322, 336.
- By UU 66/2024: 1, 16, 17, 24, 26, 29, 48, 56, 57, 81–87, 89, 92, 110, 123, 146, 172,
  185, 198 (ayat 1, 3, 4, 5), 208 (ayat 1), 223, 226, 227, 230–232, 234, 235 (ayat 3),
  236, 237 (ayat 1), 251, 253, 274, 276–281, 284, 337, 347, 352.

If the status of UU 6/2023 is ever set back to `unknown`, the first list becomes
unanswerable: the old wording stays superseded and the new wording is not cited.

Relations to regulations outside the corpus are not in the manifest: PM 7/2024 also
revokes Pasal 13 huruf c of PM 11/2023; PM 45/2021 revokes PM 8/2013; PM 39/2016 revokes
KM 3/2005; UU 17/2008 revokes UU 21/1992; UU 66/2024 also amends UU 11/2020. That
UU 66/2024 amends UU 6/2023 is left out too: its article numbers refer to UU 17/2008, so
its "Pasal 57" would wrongly supersede the whole Pasal 57 of UU 6/2023.

## Reproducing the text

`sha256` in the manifest is that of the text file. Made with pdftotext (poppler) 26.12.0.

| Text | PDF |
| --- | --- |
| `uu-17-2008.txt` | <https://peraturan.bpk.go.id/Download/28451/UU%20Nomor%2017%20Tahun%202008.pdf> |
| `uu-6-2023-pasal-57.txt` | <https://peraturan.go.id/files/uu-no-6-tahun-2023.pdf> |
| `uu-66-2024.txt` | <https://peraturan.bpk.go.id/Download/366781/UU%20Nomor%2066%20Tahun%202024.pdf> |
| `pm-39-2016.txt` | <https://peraturan.go.id/files/bn524-2016.pdf> |
| `pm-45-2021.txt` | <https://peraturan.go.id/files/bn689-2021.pdf> |
| `pm-57-2021.txt` | <https://peraturan.go.id/files/bn697-2021.pdf> |
| `pm-7-2024.txt` | <https://peraturan.bpk.go.id/Download/350400/Permenhub%20Nomor%207%20Tahun%202024.pdf> |

```sh
pdftotext -layout data/uu17-2008-bpk.pdf corpus/text/uu-17-2008.txt
pdftotext -layout data/uu66-2024.pdf     corpus/text/uu-66-2024.txt
pdftotext -layout data/pm39-2016.pdf     corpus/text/pm-39-2016.txt
pdftotext -layout data/pm45-2021.pdf     corpus/text/pm-45-2021.txt
pdftotext -layout data/pm57-2021.pdf     corpus/text/pm-57-2021.txt
# The body only; the other 587 pages are annexes.
pdftotext -layout -l 22 data/pm7-2024.pdf corpus/text/pm-7-2024.txt
# Pasal 57 only; the law amends dozens of others.
pdftotext -layout -f 403 -l 435 data/uu6-2023.pdf - |
  awk '/^ *Pasal 58 *$/{exit} /^ *Pasal 57 *$/{p=1} p' > corpus/text/uu-6-2023-pasal-57.txt
```

Use the BPK copy of UU 17/2008. In the peraturan.go.id copy the ayat numbers are
damaged from Pasal 272 on.

## Known gaps

- **KM 65 Tahun 2009 (Standar Kapal Non-Konvensi) is missing**, although the project
  README names it as the main scope. JDIH Kemenhub lists it as "Berlaku", but its only
  file is four scanned pages with five articles; the standard itself is an annex that
  is not there. Questions about equipment or construction of small vessels must
  therefore be refused, and PM 57/2021 and PM 7/2024 exclude many of them from their
  scope (PM 57 Pasal 31, PM 7 Pasal 3).
  Searched again on 25 December 2026: the full annex, and the implementing decree
  UM.008/9/20/DJPL-12, turned up only as uploads on document-sharing sites. Those copies
  cannot be checked against an official one, so they are not used. The Ministry
  has discussed a revision since 2020; no replacement was found. To close the gap, ask
  the Directorate General of Sea Transportation (or its PPID) for the annex. It is divided
  into chapters and sections instead of Pasal, so the parser needs work too.
- **Annexes are not included**: forms, checklists and technical tables of every PM.
  A provision that says "sebagaimana tercantum dalam Lampiran" cannot be followed up.
- **Elucidations (Penjelasan) are not included.** UU 6/2023 changes only the
  elucidation of Pasal 154.
- **OCR errors in UU 66/2024 and UU 6/2023.** The official PDFs are scans with a text
  layer; both sites serve the same text. Wording is kept as found, e.g. "danlatau"
  (dan/atau), "ayat (21" (ayat (2)), "Berrrsaha", and in places a word is missing.
  Quotes match the text layer, not always the printed page. Check digits, above all
  amounts in penal articles, against the PDF.
- **Penal articles**: UU 1 Tahun 2026 (Penyesuaian Pidana) may adjust sanctions in
  sector laws. Its effect on the shipping law was not checked, and the golden set has
  no question about criminal penalties.
- PM 45/2021 has two articles numbered 26. They are one provision holding both texts.
- PM 39/2016 Pasal 44 jumps from ayat (3) to ayat (6) in the official text.
