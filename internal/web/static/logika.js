// Logika murni tanpa DOM, diuji di ../test/logika.test.mjs.

export const MIN_HURUF = 3;
export const MAKS_HURUF = 500;

// \s di JavaScript tidak mencakup U+0085, yang dianggap spasi oleh verifikator Go.
const SPASI = /[\s\u0085]/u;

/** Panjang dalam karakter Unicode, bukan unit UTF-16. */
export function panjang(teks) {
  return [...teks].length;
}

// Huruf kecil dan spasi tunggal, sama dengan verifikator di server. peta[i]
// menunjuk rentang asli dari unit ke-i pada hasil normalisasi.
function normalkan(teks) {
  let hasil = "";
  const peta = [];
  let posisi = 0;
  let spasiAwal = -1;
  for (const huruf of teks) {
    if (SPASI.test(huruf)) {
      if (spasiAwal < 0) spasiAwal = posisi;
    } else {
      if (spasiAwal >= 0 && hasil !== "") {
        hasil += " ";
        peta.push([spasiAwal, posisi]);
      }
      spasiAwal = -1;
      const kecil = huruf.toLowerCase();
      for (let i = 0; i < kecil.length; i++) peta.push([posisi, posisi + huruf.length]);
      hasil += kecil;
    }
    posisi += huruf.length;
  }
  return { hasil, peta };
}

/** Letak kutipan di naskah asli sebagai [awal, akhir), atau null bila tidak ada. */
export function cariKutipan(naskah, kutipan) {
  const n = normalkan(naskah);
  const k = normalkan(kutipan).hasil;
  if (k === "") return null;
  const i = n.hasil.indexOf(k);
  if (i < 0) return null;
  return [n.peta[i][0], n.peta[i + k.length - 1][1]];
}

/** Urutkan dan satukan rentang yang bertumpuk. */
export function satukanRentang(rentang) {
  const hasil = [];
  for (const [a, b] of [...rentang].sort((x, y) => x[0] - y[0] || x[1] - y[1])) {
    const akhir = hasil[hasil.length - 1];
    if (akhir && a <= akhir[1]) akhir[1] = Math.max(akhir[1], b);
    else hasil.push([a, b]);
  }
  return hasil;
}

const BUTIR = /^\s*(?:[a-z]{1,2}\.|\d{1,3}\.|\([0-9a-z]{1,3}\)|[a-z]\)|\d{1,3}\))\s/i;

/**
 * Pecah naskah per baris tanpa mengubah isinya. Tiap baris berisi potongan
 * teks biasa dan potongan yang dikutip. `butir` menandai baris bernomor.
 */
export function susunBaris(naskah, rentang) {
  const baris = [];
  const re = /\r\n|\r|\n/g;
  let awal = 0;
  const tambah = (a, b) => {
    const potongan = [];
    let p = a;
    for (const [ra, rb] of rentang) {
      const x = Math.max(ra, a);
      const y = Math.min(rb, b);
      if (x >= y) continue;
      if (x > p) potongan.push({ teks: naskah.slice(p, x), dikutip: false });
      potongan.push({ teks: naskah.slice(x, y), dikutip: true });
      p = y;
    }
    if (p < b) potongan.push({ teks: naskah.slice(p, b), dikutip: false });
    baris.push({ butir: BUTIR.test(naskah.slice(a, b)), potongan });
  };
  for (let m; (m = re.exec(naskah)); ) {
    tambah(awal, m.index);
    awal = m.index + m[0].length;
  }
  tambah(awal, naskah.length);
  return baris;
}

/** Hanya URL absolut http/https tanpa kredensial. Selain itu null. */
export function urlAman(nilai) {
  if (typeof nilai !== "string") return null;
  try {
    const u = new URL(nilai.trim());
    if (u.protocol !== "https:" && u.protocol !== "http:") return null;
    if (u.username || u.password) return null;
    return u.href;
  } catch {
    return null;
  }
}

const BULAN = ["Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli",
  "Agustus", "September", "Oktober", "November", "Desember"];

/** "2026-12-24" menjadi "24 Desember 2026"; null bila kosong atau tak terbaca. */
export function tanggal(nilai) {
  const m = /^(\d{4})-(\d{2})-(\d{2})(?:T|$)/.exec(typeof nilai === "string" ? nilai : "");
  if (!m || !BULAN[m[2] - 1]) return null;
  return `${Number(m[3])} ${BULAN[m[2] - 1]} ${m[1]}`;
}

export function tanggalDiperiksa(nilai) {
  const t = tanggal(nilai);
  return t ? `Status diperiksa ${t}` : "Status belum diperiksa";
}

const STATUS = {
  berlaku: "Berlaku",
  diubah: "Berlaku, sudah diubah",
  dicabut: "Dicabut",
};
export function namaStatus(status) {
  return Object.hasOwn(STATUS, status) ? STATUS[status] : "Status belum diperiksa";
}

/** "BAB II PERALATAN" menjadi ["BAB II", "PERALATAN"], seperti di naskah aslinya. */
export function pecahBab(bab) {
  const m = /^\s*(BAB\s+[IVXLCDM]+[A-Z]?)\s+(\S[\s\S]*)$/i.exec(bab || "");
  return m ? [m[1], m[2]] : [(bab || "").trim()].filter(Boolean);
}

/** Satu lembar per ketentuan, walaupun ketentuan itu dikutip beberapa kali. */
export function kelompokkan(sitasi) {
  const lembar = new Map();
  for (const s of sitasi) {
    const kunci = JSON.stringify([s.regulation, s.path, s.provision_text]);
    if (!lembar.has(kunci)) lembar.set(kunci, { ...s, kutipan: [] });
    const l = lembar.get(kunci);
    if (!l.kutipan.includes(s.quote)) l.kutipan.push(s.quote);
  }
  return [...lembar.values()];
}

/** Teks sitasi untuk ditempel ke laporan. */
export function teksSitasi(lembar) {
  const rapi = (s) => s.trim().replace(/\s+/g, " ");
  const baris = lembar.kutipan.map((k) => `"${rapi(k)}"`);
  const judul = lembar.judul ? ` tentang ${rapi(lembar.judul).replace(/^tentang\s+/i, "")}` : "";
  baris.push(`${lembar.path}, ${lembar.regulation}${judul}.`);
  baris.push(`${namaStatus(lembar.status)}. ${tanggalDiperiksa(lembar.status_checked_at)}.`);
  for (const p of lembar.amended_by) baris.push(`${kalimatPerubahan(p, "by")}.`);
  const url = urlAman(lembar.url_sumber);
  if (url) baris.push(url);
  return baris.join("\n");
}

export function kalimatPerubahan(p, arah) {
  const kata = {
    by: { mengubah: "Diubah oleh", mencabut: "Dicabut oleh" },
    to: { mengubah: "Mengubah", mencabut: "Mencabut" },
  }[arah];
  if (!kata) return `Terkait dengan ${p.regulation}`;
  return `${kata[p.tipe] || (arah === "by" ? "Dipengaruhi oleh" : "Memengaruhi")} ${p.regulation}`;
}

const teks = (v) => typeof v === "string";
const larik = (v) => (Array.isArray(v) ? v : []);
const perubahan = (v) => larik(v).filter((p) => p && teks(p.regulation));

/**
 * Periksa bentuk balasan /api/ask. Jawaban tanpa sitasi yang lengkap dianggap
 * rusak (null): antarmuka tidak pernah menampilkan jawaban tanpa bukti.
 */
export function bacaJawaban(d) {
  if (!d || typeof d !== "object") return null;
  if (d.refused === true) {
    const dekat = larik(d.related).filter((s) => s && teks(s.regulation) && teks(s.path) && teks(s.provision_text));
    return {
      refused: true,
      refusal_reason: d.refusal_reason,
      related: dekat.map((s) => ({ ...s, kutipan: [], amended_by: perubahan(s.amended_by) })),
    };
  }
  if (d.refused !== false || !teks(d.text) || !d.text.trim()) return null;
  const sitasi = larik(d.citations);
  const lengkap = (s) => s && teks(s.regulation) && teks(s.path) &&
    teks(s.quote) && s.quote.trim() && teks(s.provision_text);
  if (sitasi.length === 0 || !sitasi.every(lengkap)) return null;
  return {
    refused: false,
    text: d.text,
    citations: sitasi.map((s) => ({ ...s, amended_by: perubahan(s.amended_by) })),
    model: teks(d.model) ? d.model : "",
    latency_ms: Number.isFinite(d.latency_ms) ? d.latency_ms : null,
  };
}

export function bacaPeraturan(d) {
  if (!d || !Array.isArray(d.regulations)) return null;
  return d.regulations
    .filter((r) => r && teks(r.regulation))
    .map((r) => ({ ...r, citable: r.citable === true, amendments: perubahan(r.amendments) }));
}

/** Retry-After berupa detik atau tanggal HTTP. Hasil dalam detik, atau 0. */
export function bacaRetryAfter(nilai, sekarang = Date.now()) {
  if (!nilai) return 0;
  const s = /^\s*\d+\s*$/.test(nilai)
    ? Number(nilai)
    : Math.ceil((Date.parse(nilai) - sekarang) / 1000);
  return Number.isFinite(s) && s > 0 ? Math.min(s, 3600) : 0;
}

export function lama(detik) {
  if (detik < 60) return `${detik} detik`;
  const m = Math.floor(detik / 60);
  const s = detik % 60;
  return s ? `${m} menit ${s} detik` : `${m} menit`;
}

const GALAT = {
  invalid_request: ["Pertanyaan tidak dapat diproses",
    `Periksa pertanyaannya: panjangnya harus ${MIN_HURUF} sampai ${MAKS_HURUF} karakter.`, "ubah"],
  payload_too_large: ["Pertanyaan terlalu panjang",
    `Ringkas menjadi paling banyak ${MAKS_HURUF} karakter, lalu kirim lagi.`, "ubah"],
  unsupported_media_type: ["Halaman ini perlu dimuat ulang",
    "Server menolak format kiriman dari halaman ini. Salin pertanyaan Anda, lalu muat ulang halaman.", "tidak"],
  rate_limited: ["Terlalu banyak pertanyaan dalam waktu singkat",
    "Jumlah pertanyaan dibatasi. Tunggu sebentar, lalu kirim lagi.", "ulang"],
  busy: ["Server sedang mengerjakan pertanyaan lain",
    "Antreannya penuh. Pertanyaan Anda belum diproses. Tunggu sebentar, lalu kirim lagi.", "ulang"],
  unavailable: ["Layanan sedang tidak tersedia",
    "Basis data peraturan atau model bahasa tidak dapat dihubungi. Coba lagi beberapa menit lagi. Sementara itu, naskah resmi tetap bisa dibuka lewat daftar peraturan.", "ulang"],
  timeout: ["Waktu pengerjaan habis",
    "Server berhenti sebelum jawabannya selesai. Persempit ke satu hal, misalnya satu jenis kapal atau satu alat, lalu kirim lagi.", "ulang"],
  internal: ["Terjadi kesalahan di server",
    "Pertanyaan Anda tidak terjawab. Coba lagi. Jika terulang, beri tahu pengelola layanan ini.", "ulang"],
  luring: ["Perangkat Anda sedang luring",
    "Sambungkan ke internet, lalu kirim lagi. Pertanyaan Anda masih ada di kolom.", "ulang"],
  jaringan: ["Tidak dapat terhubung ke server",
    "Sambungan terputus atau server tidak menjawab. Periksa jaringan Anda, lalu kirim lagi.", "ulang"],
  tidak_terbaca: ["Balasan server tidak dapat dibaca",
    "Balasan yang diterima tidak lengkap atau bukan dari layanan ini, jadi tidak ditampilkan. Jika Anda memakai Wi-Fi publik, pastikan sudah masuk ke jaringannya, lalu coba lagi.", "ulang"],
};

const DARI_STATUS = { 400: "invalid_request", 413: "payload_too_large", 415: "unsupported_media_type",
  429: "rate_limited", 502: "unavailable", 503: "unavailable", 504: "timeout" };

/** Kode galat dari badan JSON; tanpa itu, dari status HTTP. */
export function kodeGalat(status, badan) {
  const kode = badan && badan.error && badan.error.code;
  if (teks(kode) && Object.hasOwn(GALAT, kode)) return kode;
  return DARI_STATUS[status] || (status >= 500 ? "internal" : "tidak_terbaca");
}

export function penjelasanGalat(kode) {
  const [judul, isi, tindakan] = GALAT[kode] || GALAT.internal;
  return { judul, isi, tindakan };
}
