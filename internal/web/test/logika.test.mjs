// Jalankan: node --test internal/web/test/*   atau   bun test internal/web/test
import assert from "node:assert/strict";
import { test } from "node:test";
import * as L from "../static/logika.js";

const potong = (n, k) => {
  const r = L.cariKutipan(n, k);
  return r && n.slice(...r);
};

test("kutipan ditemukan walau huruf besar dan spasi berbeda", () => {
  const n = "Setiap Kapal Kecil  wajib dilengkapi\n   baju penolong\tsejumlah penumpang.";
  assert.equal(potong(n, "kapal kecil wajib DILENGKAPI baju penolong"),
    "Kapal Kecil  wajib dilengkapi\n   baju penolong");
  assert.equal(potong(n, "  penumpang. \n"), "penumpang.");
  assert.equal(potong("\n  Awal teks", "awal"), "Awal");
});

test("indeks tetap benar saat huruf kecil mengubah panjang teks", () => {
  assert.equal(potong("İİ wajib 🚢 baju\u0085penolong", "🚢 BAJU penolong"), "🚢 baju\u0085penolong");
});

test("kutipan yang tidak ada atau kosong menghasilkan null", () => {
  assert.equal(L.cariKutipan("wajib baju penolong", "jaket"), null);
  assert.equal(L.cariKutipan("abc", " \n "), null);
  assert.equal(L.cariKutipan("", "a"), null);
});

test("rentang bertumpuk disatukan", () => {
  assert.deepEqual(L.satukanRentang([[8, 12], [0, 3], [2, 5], [12, 13]]), [[0, 5], [8, 13]]);
});

test("susunBaris menjaga isi, baris, dan kutipan lintas baris", () => {
  const n = "Syarat:\r\na. berwarna jingga; dan\n\nb. dilengkapi peluit.";
  const r = L.cariKutipan(n, "jingga; dan b. dilengkapi");
  const b = L.susunBaris(n, [r]);
  assert.deepEqual(b.map((x) => x.potongan.map((p) => p.teks).join("")),
    ["Syarat:", "a. berwarna jingga; dan", "", "b. dilengkapi peluit."]);
  assert.deepEqual(b.map((x) => x.butir), [false, true, false, true]);
  assert.deepEqual(b.flatMap((x) => x.potongan).filter((p) => p.dikutip).map((p) => p.teks),
    ["jingga; dan", "b. dilengkapi"]);
});

test("urlAman hanya menerima http dan https", () => {
  assert.equal(L.urlAman("https://peraturan.go.id/a b"), "https://peraturan.go.id/a%20b");
  for (const u of ["javascript:alert(1)", " JaVaScript:alert(1)", "java\nscript:alert(1)", "data:text/html,x",
    "//evil.test", "/lokal", "", null, 3, "https://peraturan.go.id@evil.test/"]) {
    assert.equal(L.urlAman(u), null, String(u));
  }
});

test("tanggal", () => {
  assert.equal(L.tanggal("2026-12-04"), "4 Desember 2026");
  assert.equal(L.tanggal("2026-13-04"), null);
  assert.equal(L.tanggalDiperiksa(null), "Status belum diperiksa");
});

test("status tak dikenal tidak pernah tampil sebagai berlaku", () => {
  assert.equal(L.namaStatus("unknown"), "Status belum diperiksa");
  assert.equal(L.namaStatus("constructor"), "Status belum diperiksa");
});

const sitasi = { regulation: "PM 99 Tahun 2099", path: "Pasal 2", quote: "baju  penolong",
  provision_text: "wajib baju penolong dan peluit", judul: "Contoh", status: "diubah",
  status_checked_at: null, url_sumber: "javascript:x", amended_by: [{ regulation: "PM 1 Tahun 2100", tipe: "mengubah" }] };

test("ketentuan yang sama menjadi satu lembar", () => {
  const l = L.kelompokkan([sitasi, { ...sitasi, quote: "peluit" }, sitasi, { ...sitasi, path: "Pasal 3" }]);
  assert.deepEqual(l.map((x) => x.kutipan), [["baju  penolong", "peluit"], ["baju  penolong"]]);
});

test("teksSitasi memuat status dan perubahan, tanpa URL berbahaya", () => {
  assert.equal(L.teksSitasi(L.kelompokkan([sitasi])[0]),
    '"baju penolong"\nPasal 2, PM 99 Tahun 2099 tentang Contoh.\n' +
    "Berlaku, sudah diubah. Status belum diperiksa.\nDiubah oleh PM 1 Tahun 2100.");
});

test("jawaban tanpa sitasi lengkap ditolak", () => {
  const j = { refused: false, text: "Wajib.", citations: [sitasi] };
  assert.equal(L.bacaJawaban(j).citations.length, 1);
  assert.deepEqual(L.bacaJawaban({ ...j, citations: [{ ...sitasi, amended_by: null }] }).citations[0].amended_by, []);
  for (const x of [null, "x", {}, { ...j, citations: [] }, { ...j, text: " " },
    { ...j, citations: [{ ...sitasi, quote: " " }] }, { ...j, citations: [sitasi, null] }]) {
    assert.equal(L.bacaJawaban(x), null);
  }
  assert.equal(L.bacaJawaban({ refused: true, refusal_reason: "not_found" }).refused, true);
  const dekat = L.bacaJawaban({ refused: true, related: [{ ...sitasi, quote: undefined }, { path: "x" }] }).related;
  assert.equal(dekat.length, 1);
  assert.deepEqual(dekat[0].kutipan, []);
});

test("Retry-After detik, tanggal, dan nilai rusak", () => {
  assert.equal(L.bacaRetryAfter("20"), 20);
  assert.equal(L.bacaRetryAfter("Thu, 24 Dec 2026 10:00:30 GMT", Date.UTC(2026, 11, 24, 10)), 30);
  for (const v of [null, "x", "0", "-5"]) assert.equal(L.bacaRetryAfter(v), 0);
});

test("setiap kode kontrak punya penjelasan sendiri", () => {
  const kode = ["invalid_request", "payload_too_large", "unsupported_media_type", "rate_limited",
    "busy", "unavailable", "timeout", "internal"];
  assert.equal(new Set(kode.map((k) => L.penjelasanGalat(k).judul)).size, kode.length);
  for (const k of kode) assert.equal(L.kodeGalat(500, { error: { code: k } }), k);
  assert.equal(L.kodeGalat(502, null), "unavailable");
  assert.equal(L.kodeGalat(500, { error: { code: "toString" } }), "internal");
  assert.equal(L.kodeGalat(404, null), "tidak_terbaca");
});

test("panjang dihitung per karakter, lama dalam menit", () => {
  assert.equal(L.panjang("a🚢"), 2);
  assert.equal(L.lama(59), "59 detik");
  assert.equal(L.lama(75), "1 menit 15 detik");
  assert.equal(L.lama(120), "2 menit");
});

test("bab dipecah seperti naskah asli", () => {
  assert.deepEqual(L.pecahBab("BAB II PERALATAN KESELAMATAN"), ["BAB II", "PERALATAN KESELAMATAN"]);
  assert.deepEqual(L.pecahBab(""), []);
});
