import {
  MIN_HURUF, MAKS_HURUF, bacaJawaban, bacaPeraturan, bacaRetryAfter, cariKutipan, kalimatPerubahan,
  kelompokkan, kodeGalat, lama, namaStatus, panjang, pecahBab, penjelasanGalat, satukanRentang,
  susunBaris, tanggalDiperiksa, teksSitasi, urlAman,
} from "./logika.js";

const $ = (id) => document.getElementById(id);
const formulir = $("formulir");
const kolom = $("pertanyaan");
const tombolKirim = $("kirim");
const hasil = $("hasil");
const bukti = $("bukti");

/** Buat elemen. Data hanya masuk sebagai teks, tidak pernah sebagai HTML. */
function el(tag, atribut = {}, ...anak) {
  const e = document.createElement(tag);
  for (const [nama, nilai] of Object.entries(atribut)) {
    if (nama === "klik") e.addEventListener("click", nilai);
    else if (nilai === true) e.setAttribute(nama, "");
    else if (nilai !== false && nilai != null) e.setAttribute(nama, nilai);
  }
  e.append(...anak.flat().filter((a) => a != null && a !== false));
  return e;
}

const tombol = (teks, klik, kelas) => el("button", { type: "button", class: kelas, klik }, teks);

function kabarkan(teks) {
  const k = $("kabar");
  k.textContent = "";
  // Jeda agar kabar yang sama dibacakan lagi.
  setTimeout(() => { k.textContent = teks; }, 50);
}

function gulirKe(e, blok = "start") {
  const tenang = matchMedia("(prefers-reduced-motion: reduce)").matches;
  e.scrollIntoView({ block: blok, behavior: tenang ? "auto" : "smooth" });
}

function fokus(e, blok) {
  e.setAttribute("tabindex", "-1");
  e.focus({ preventScroll: true });
  gulirKe(e, blok);
}

// Di layar lebar ringkasan menempel di samping naskah, jadi yang dituju adalah
// naskahnya. Di layar sempit ringkasan dibaca lebih dulu.
function fokusHasil(judul) {
  if (bukti.hidden || !matchMedia("(min-width: 60rem)").matches) {
    fokus(judul);
    return;
  }
  judul.setAttribute("tabindex", "-1");
  judul.focus({ preventScroll: true });
  gulirKe(bukti);
}

/* Formulir */

let berjalan = null; // { kendali, detak } selama menunggu jawaban
let detakTunda = null; // hitung mundur Retry-After

function hitung() {
  const n = panjang(kolom.value.trim());
  const h = $("hitung");
  h.textContent = n > MAKS_HURUF ? `Lebih ${n - MAKS_HURUF} dari ${MAKS_HURUF}` : `${n} dari ${MAKS_HURUF}`;
  h.classList.toggle("lebih", n > MAKS_HURUF);
  return n;
}

function galatInput(teks) {
  $("galat-input").textContent = teks;
  if (teks) kolom.setAttribute("aria-invalid", "true");
  else kolom.removeAttribute("aria-invalid");
}

function isiKolom(teks) {
  kolom.value = teks;
  galatInput("");
  hitung();
  kolom.focus();
  gulirKe(kolom, "center");
}

function kirimPertanyaan() {
  if (berjalan) return;
  const n = hitung();
  if (n < MIN_HURUF || n > MAKS_HURUF) {
    galatInput(n < MIN_HURUF
      ? `Tulis pertanyaan, paling sedikit ${MIN_HURUF} karakter.`
      : `Pertanyaan terlalu panjang. Kurangi ${n - MAKS_HURUF} karakter.`);
    kolom.focus();
    return;
  }
  galatInput("");
  tanyakan(kolom.value.trim());
}

formulir.addEventListener("submit", (e) => {
  e.preventDefault();
  kirimPertanyaan();
});
kolom.addEventListener("input", () => {
  if (hitung() <= MAKS_HURUF) galatInput("");
});
kolom.addEventListener("keydown", (e) => {
  if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.repeat) return;
  e.preventDefault();
  kirimPertanyaan();
});
for (const b of $("contoh").querySelectorAll("button")) {
  b.addEventListener("click", () => isiKolom(b.textContent));
}

/* Tampilan hasil */

function tampilkanHasil(kelas, ...isi) {
  clearInterval(detakTunda);
  hasil.className = `hasil ${kelas}`;
  hasil.replaceChildren(...isi);
  hasil.hidden = false;
  $("contoh").hidden = true;
  bukti.hidden = true;
  bukti.replaceChildren();
  document.body.classList.remove("ada-bukti");
}

const ditanya = (q) => el("p", { class: "ditanya" }, q);
const tombolUbah = (q, kelas) => tombol("Ubah pertanyaan", () => isiKolom(q), kelas);
const langkah = (...isi) => el("ul", { class: "langkah" }, isi.map((i) => el("li", {}, i)));
const tautanDaftar = () => el("a", { href: "#cakupan" }, "daftar peraturan");

function tampilkanJawaban(q, jawaban, baru) {
  const lembar = kelompokkan(jawaban.citations);
  const judul = el("h2", {}, "Ringkasan jawaban");
  const catatan = ["Ringkasan ini disusun otomatis. Yang menjadi pegangan adalah bunyi aturannya."];
  if (jawaban.model && jawaban.latency_ms != null) {
    catatan.push(` Disusun oleh ${jawaban.model} dalam ${lama(Math.max(1, Math.round(jawaban.latency_ms / 1000)))}.`);
  }
  tampilkanHasil("",
    judul,
    ditanya(q),
    el("p", { class: "ringkasan" }, jawaban.text),
    el("div", { class: "dasar" },
      el("h3", {}, "Dasar jawaban"),
      el("ul", {}, lembar.map((l, i) => el("li", {},
        el("a", { href: `#bukti-${i + 1}`, klik: (e) => { e.preventDefault(); keBukti(i + 1); } },
          `${l.path}, ${l.regulation}`))))),
    el("p", { class: "catatan" }, catatan),
  );
  bukti.replaceChildren(
    el("h2", { id: "judul-bukti" }, "Bunyi aturannya"),
    el("p", { class: "arahan" }, "Bagian yang disorot adalah kutipan yang menjadi dasar jawaban."),
    ...lembar.map((l, i) => buatLembar(l, i + 1)));
  bukti.classList.toggle("baru", baru);
  bukti.hidden = false;
  document.body.classList.add("ada-bukti");
  return judul;
}

// Naskah bisa lebih panjang dari layar; dalam hal itu tuju sorotannya.
function keBukti(nomor) {
  const lembar = $(`bukti-${nomor}`);
  const tanda = lembar.querySelector("mark, blockquote");
  const muat = lembar.offsetHeight < innerHeight * 0.85;
  fokus(muat || !tanda ? lembar : tanda, muat || !tanda ? "start" : "center");
}

const KELAS_STATUS = { berlaku: "berlaku", diubah: "diubah", dicabut: "dicabut" };

function keadaan(r) {
  const lencana = el("span", { class: `status status-${KELAS_STATUS[r.status] || "lain"}` }, namaStatus(r.status));
  const diperiksa = tanggalDiperiksa(r.status_checked_at);
  return el("div", { class: "keadaan" }, lencana, diperiksa !== lencana.textContent && el("span", {}, diperiksa));
}

function tautanResmi(url, kelas, nama) {
  const aman = urlAman(url);
  if (!aman) return el("span", { class: "catatan" }, "Tautan naskah resmi belum tersedia.");
  return el("a", { class: kelas, href: aman, target: "_blank", rel: "noopener noreferrer" },
    "Buka naskah resmi", el("span", { class: "khusus-pembaca" }, ` ${nama}, di tab baru`));
}

function buatLembar(l, nomor) {
  const letak = l.kutipan.map((k) => cariKutipan(l.provision_text, k));
  const rentang = satukanRentang(letak.filter(Boolean));
  const takTerletak = l.kutipan.filter((_, i) => !letak[i]);

  const naskah = el("div", { class: "naskah" });
  const bab = pecahBab(l.bab);
  if (bab.length) naskah.append(el("p", { class: "naskah-bab" }, bab.map((b) => el("span", {}, b, " "))));
  naskah.append(el("p", { class: "naskah-pasal", id: `pasal-${nomor}` }, l.path));
  for (const b of susunBaris(l.provision_text, rentang)) {
    naskah.append(el("span", { class: b.butir ? "baris butir" : "baris" },
      b.potongan.map((p) => (p.dikutip ? el("mark", {}, p.teks) : p.teks))));
  }
  const tanda = naskah.querySelectorAll("mark");
  if (tanda.length) {
    tanda[0].classList.add("kutip-awal");
    tanda[tanda.length - 1].classList.add("kutip-akhir");
  }
  if (takTerletak.length) {
    naskah.append(el("div", { class: "kutipan-terpisah" },
      el("p", {}, "Kutipan ini tidak dapat disorot di dalam naskah. Bandingkan sendiri dengan teks di atas:"),
      takTerletak.map((k) => el("blockquote", {}, el("mark", {}, k)))));
  }

  const lembar = el("article", {
    class: "lembar", id: `bukti-${nomor}`, tabindex: "-1", "aria-labelledby": `peraturan-${nomor} pasal-${nomor}`,
  });
  const url = urlAman(l.url_sumber);
  lembar.append(
    el("header", { class: "identitas" },
      el("h3", { id: `peraturan-${nomor}` }, l.regulation),
      l.judul && el("p", { class: "judul" }, l.judul),
      keadaan(l)),
    naskah,
    ...(l.amended_by.length || l.status === "diubah" ? [peringatanPerubahan(l.amended_by)] : []),
    el("div", { class: "tindakan" },
      tombol(l.kutipan.length ? "Salin kutipan" : "Salin rujukan", (e) => salin(e.currentTarget, teksSitasi(l))),
      tombol(l.kutipan.length ? "Cetak kutipan" : "Cetak pasal", () => cetak(lembar)),
      tautanResmi(l.url_sumber, "tombol", l.regulation),
      url && el("span", { class: "alamat" }, `Naskah resmi: ${url}`)));
  return lembar;
}

function peringatanPerubahan(perubahan) {
  const kalimat = perubahan.length
    ? `${perubahan.map((p) => kalimatPerubahan(p, "by")).join(". ")}.`
    : "Peraturan ini sudah diubah.";
  return el("p", { class: "peringatan" },
    el("strong", {}, kalimat),
    "Pastikan pasal ini tidak ikut berubah sebelum memakainya.");
}

/* Salin dan cetak */

async function salin(b, teks) {
  let berhasil = false;
  try {
    await navigator.clipboard.writeText(teks);
    berhasil = true;
  } catch {
    // Clipboard API tidak ada di HTTP biasa, misalnya lewat jaringan lokal.
    const t = el("textarea", { class: "khusus-pembaca", readonly: true });
    t.value = teks;
    b.after(t);
    t.select();
    try { berhasil = document.execCommand("copy"); } catch { /* lanjut ke salin manual */ }
    t.remove();
    b.focus();
  }
  if (berhasil) {
    b.textContent = "Kutipan tersalin";
    kabarkan("Kutipan tersalin.");
    setTimeout(() => { b.textContent = "Salin kutipan"; }, 2500);
    return;
  }
  let manual = b.parentElement.querySelector(".salin-manual");
  if (!manual) {
    const t = el("textarea", { readonly: true, rows: 5 });
    t.value = teks;
    manual = el("label", { class: "salin-manual" }, "Peramban menolak menyalin. Salin teks ini:", t);
    b.parentElement.append(manual);
  }
  const t = manual.querySelector("textarea");
  t.focus();
  t.select();
}

function cetak(lembar) {
  document.body.classList.add("cetak-satu");
  lembar.classList.add("dicetak");
  addEventListener("afterprint", () => {
    document.body.classList.remove("cetak-satu");
    lembar.classList.remove("dicetak");
  }, { once: true });
  print();
}

/* Penolakan */

// Tanpa jawaban, pembaca tetap mendapat bunyi pasal yang paling dekat.
function tampilkanTerdekat(lembar) {
  if (!lembar.length) return;
  bukti.replaceChildren(
    el("h2", { id: "judul-bukti" }, "Pasal yang paling mendekati"),
    el("p", { class: "arahan" }, "Belum tentu menjawab pertanyaan Anda. Baca dan nilai sendiri bunyinya."),
    ...lembar.map((l, i) => buatLembar(l, i + 1)));
  bukti.hidden = false;
  document.body.classList.add("ada-bukti");
}

function tampilkanPenolakan(q, alasan, terdekat) {
  const judul = isiPenolakan(q, alasan, terdekat.length > 0);
  tampilkanTerdekat(terdekat);
  return judul;
}

function isiPenolakan(q, alasan, adaTerdekat) {
  let judul;
  if (alasan === "unverified") {
    judul = el("h2", {}, "Jawaban ditahan karena tidak bisa dibuktikan");
    tampilkanHasil("awas", judul, ditanya(q),
      el("p", {}, "Jawaban sudah disusun dua kali, tetapi isi atau kutipannya tidak cocok dengan bunyi peraturan. Karena itu jawabannya tidak ditampilkan."),
      el("h3", {}, "Yang bisa Anda lakukan"),
      langkah(
        "Persempit pertanyaan ke satu hal. Mengirim pertanyaan yang sama biasanya memberi hasil yang sama.",
        "Sebutkan peraturan atau pasalnya jika Anda tahu.",
        el("span", {}, "Baca langsung naskah resminya lewat ", tautanDaftar(), ".")),
      el("div", { class: "tombol-baris" }, tombolUbah(q, "utama")));
  } else if (alasan === "not_found") {
    judul = el("h2", {}, adaTerdekat ? "Jawaban pasti tidak ditemukan" : "Tidak ditemukan dalam peraturan yang dicakup");
    tampilkanHasil("", judul, ditanya(q),
      el("p", {}, adaTerdekat
        ? "Jangkar tidak dapat memastikan jawabannya. Periksa pasal yang paling mendekati; aturannya juga bisa ada di peraturan lain yang belum dicakup."
        : "Aturannya mungkin tetap ada di peraturan lain yang belum dicakup."),
      el("h3", {}, "Yang bisa Anda lakukan"),
      langkah(
        "Pakai istilah peraturan, misalnya “baju penolong” dan bukan “pelampung”.",
        el("span", {}, "Lihat ", tautanDaftar(), " untuk memastikan topiknya dicakup."),
        "Tanyakan kepada kantor kesyahbandaran atau otoritas pelabuhan setempat."),
      el("div", { class: "tombol-baris" }, tombolUbah(q, "utama")));
  } else {
    judul = el("h2", {}, "Pertanyaan ini tidak dijawab");
    tampilkanHasil("", judul, ditanya(q),
      el("p", {}, "Server tidak memberikan jawaban yang bisa dibuktikan. Ubah pertanyaannya, lalu coba lagi."),
      el("div", { class: "tombol-baris" }, tombolUbah(q, "utama")));
  }
  return judul;
}

/* Galat */

function tampilkanGalat(q, kode, tunda, pesan) {
  const { judul: teksJudul, isi, tindakan } = penjelasanGalat(kode);
  const judul = el("h2", {}, teksJudul);
  const baris = el("div", { class: "tombol-baris" });
  let ulang = null;
  if (tindakan === "ulang") {
    ulang = tombol("Kirim lagi", () => {
      if (ulang.getAttribute("aria-disabled") !== "true" && !berjalan) tanyakan(q);
    }, "utama");
    baris.append(ulang, tombolUbah(q));
  } else {
    baris.append(tombolUbah(q, "utama"));
  }
  tampilkanHasil("awas", judul, ditanya(q), el("p", {}, isi),
    kode === "invalid_request" && pesan ? el("p", {}, `Keterangan server: ${pesan}`) : "", baris);
  if (ulang && tunda > 0) hitungMundur(ulang, tunda);
  return judul;
}

function hitungMundur(b, detik) {
  const selesai = performance.now() + detik * 1000;
  const perbarui = () => {
    const sisa = Math.ceil((selesai - performance.now()) / 1000);
    if (sisa > 0) {
      b.textContent = `Kirim lagi dalam ${lama(sisa)}`;
      return;
    }
    clearInterval(detakTunda);
    b.removeAttribute("aria-disabled");
    b.textContent = "Kirim lagi";
    kabarkan("Pertanyaan sudah bisa dikirim lagi.");
  };
  b.setAttribute("aria-disabled", "true");
  perbarui();
  detakTunda = setInterval(perbarui, 1000);
}

/* Menunggu */

function tampilkanMenunggu(q, kendali) {
  const judul = el("h2", { tabindex: "-1" }, "Mencari pasal dan mencocokkan kutipan");
  const waktu = el("p", { class: "waktu", "aria-hidden": "true" }, "0 detik");
  const ruas = Array.from({ length: 9 }, () => el("i"));
  const catatan = el("p", {}, "Biasanya selesai dalam 5 sampai 90 detik. Kemajuannya tidak bisa diperkirakan, jadi yang tampil hanya waktu yang sudah berjalan.");
  tampilkanHasil("menunggu", judul, ditanya(q), waktu,
    el("div", { "aria-hidden": "true" },
      el("div", { class: "skala" }, ruas),
      el("div", { class: "skala-angka" }, ["0", "30", "60", "90 detik"].map((t) => el("span", {}, t)))),
    catatan,
    el("div", { class: "tombol-baris" }, tombol("Batalkan", () => kendali.abort())));

  const mulai = performance.now();
  let terakhir = 0;
  const detak = setInterval(() => {
    const detik = Math.floor((performance.now() - mulai) / 1000);
    waktu.textContent = lama(detik);
    ruas.forEach((r, i) => r.classList.toggle("lewat", detik >= (i + 1) * 10));
    if (detik >= 90 && terakhir < 90) {
      catatan.textContent = "Ini lebih lama dari biasanya. Anda bisa terus menunggu, atau batalkan dan persempit pertanyaannya.";
    }
    // Pembaca layar cukup diberi tahu sesekali, bukan tiap detik.
    const tonggak = [90, 60, 30, 10].find((t) => detik >= t) || 0;
    if (tonggak > terakhir) {
      terakhir = tonggak;
      kabarkan(tonggak === 90 ? catatan.textContent : `Masih mencari, sudah ${lama(tonggak)}.`);
    }
  }, 250);
  return { judul, detak };
}

async function minta(q, signal) {
  if (navigator.onLine === false) return { kode: "luring" };
  let balasan;
  let badan = null;
  try {
    balasan = await fetch("/api/ask", {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({ question: q }),
      cache: "no-store",
      signal,
    });
    const teks = await balasan.text();
    try { badan = JSON.parse(teks); } catch { /* ditangani sebagai balasan tak terbaca */ }
  } catch (e) {
    if (signal.aborted) throw e;
    return { kode: navigator.onLine === false ? "luring" : "jaringan" };
  }
  if (!balasan.ok) {
    const pesan = badan?.error?.message;
    return {
      kode: kodeGalat(balasan.status, badan),
      tunda: bacaRetryAfter(balasan.headers.get("Retry-After")),
      pesan: typeof pesan === "string" ? pesan : "",
    };
  }
  const jawaban = bacaJawaban(badan);
  return jawaban ? { jawaban } : { kode: "tidak_terbaca" };
}

async function tanyakan(q) {
  const kendali = new AbortController();
  tombolKirim.disabled = true;
  const { judul, detak } = tampilkanMenunggu(q, kendali);
  berjalan = kendali;
  gambarRiwayat(null);
  fokus(judul);

  let r = null;
  try {
    r = await minta(q, kendali.signal);
  } catch (e) {
    if (!kendali.signal.aborted) {
      console.error(e);
      r = { kode: "tidak_terbaca" };
    }
  } finally {
    clearInterval(detak);
    berjalan = null;
    tombolKirim.disabled = false;
  }

  // Jangan rebut fokus bila pengguna sudah berpindah ke bagian lain.
  const ikut = hasil.contains(document.activeElement) || document.activeElement === document.body;
  let tujuan;
  if (!r) {
    tujuan = el("h2", {}, "Pencarian dibatalkan");
    tampilkanHasil("", tujuan, ditanya(q),
      el("p", {}, "Tidak ada jawaban yang ditampilkan."),
      el("div", { class: "tombol-baris" },
        tombol("Kirim lagi", () => { if (!berjalan) tanyakan(q); }, "utama"), tombolUbah(q)));
  } else if (r.jawaban) {
    riwayat.unshift({ q, jawaban: r.jawaban });
    tujuan = tampilkanCatatan(riwayat[0], true);
  } else {
    tujuan = tampilkanGalat(q, r.kode, r.tunda, r.pesan);
  }
  gambarRiwayat(r?.jawaban ? riwayat[0] : null);
  if (ikut) fokusHasil(tujuan);
  else kabarkan(tujuan.textContent);
}

/* Riwayat: hanya di memori, karena pertanyaan bisa bersifat rahasia. */

const riwayat = [];

function tampilkanCatatan({ q, jawaban }, baru) {
  return jawaban.refused ? tampilkanPenolakan(q, jawaban.refusal_reason, jawaban.related) : tampilkanJawaban(q, jawaban, baru);
}

function keteranganRiwayat({ jawaban }) {
  if (!jawaban.refused) {
    const l = kelompokkan(jawaban.citations);
    return l.length > 1 ? `${l[0].path}, dan ${l.length - 1} lainnya` : `${l[0].path}, ${l[0].regulation}`;
  }
  return { not_found: "Tidak ditemukan", unverified: "Jawaban ditahan" }[jawaban.refusal_reason] || "Tidak dijawab";
}

function gambarRiwayat(aktif) {
  $("riwayat").hidden = riwayat.length === 0;
  $("riwayat-judul").textContent = `Riwayat (${riwayat.length})`;
  $("riwayat-hapus").disabled = Boolean(berjalan);
  $("riwayat-isi").replaceChildren(...riwayat.map((c) => {
    const b = tombol(c.q, () => {
      const tujuan = tampilkanCatatan(c, false);
      gambarRiwayat(c);
      fokusHasil(tujuan);
    });
    b.append(el("span", {}, keteranganRiwayat(c)));
    b.disabled = Boolean(berjalan);
    if (c === aktif) b.setAttribute("aria-current", "true");
    return el("li", {}, b);
  }));
}

$("riwayat-hapus").addEventListener("click", () => {
  riwayat.length = 0;
  hasil.hidden = true;
  hasil.replaceChildren();
  bukti.hidden = true;
  bukti.replaceChildren();
  document.body.classList.remove("ada-bukti");
  $("contoh").hidden = false;
  $("riwayat").open = false;
  gambarRiwayat(null);
  isiKolom("");
  kabarkan("Riwayat dihapus.");
});

/* Daftar peraturan */

function butirPeraturan(r) {
  const rincian = Number.isInteger(r.provisions) ? [`${r.provisions} ketentuan.`] : [];
  return el("li", {},
    el("h4", {}, r.regulation),
    r.judul && el("p", {}, r.judul),
    keadaan(r),
    rincian.length > 0 && el("p", { class: "rincian" }, rincian),
    r.amendments.map((p) => el("p", { class: p.direction === "by" ? "ubahan" : "rincian" },
      `${kalimatPerubahan(p, p.direction)}.`)),
    tautanResmi(r.url_sumber, null, r.regulation));
}

async function muatPeraturan() {
  const isi = $("cakupan-isi");
  isi.replaceChildren(el("p", { class: "muatan" }, "Memuat daftar peraturan…"));
  let daftar = null;
  try {
    const b = await fetch("/api/regulations", { headers: { Accept: "application/json" }, signal: AbortSignal.timeout(20000) });
    if (b.ok) daftar = bacaPeraturan(await b.json());
  } catch { /* ditampilkan di bawah */ }

  if (!daftar) {
    isi.replaceChildren(el("div", { class: "muatan", role: "alert" },
      el("p", {}, "Daftar peraturan gagal dimuat. Periksa jaringan Anda, lalu muat lagi."),
      tombol("Muat lagi", muatPeraturan)));
    return;
  }
  if (daftar.length === 0) {
    isi.replaceChildren(el("p", { class: "muatan" }, "Belum ada peraturan yang dimuat, jadi pertanyaan belum bisa dijawab."));
    return;
  }
  const bagian = (judul, keterangan, butir) => (butir.length
    ? [el("h3", {}, judul), el("p", {}, keterangan), el("ul", { class: "daftar" }, butir.map(butirPeraturan))]
    : []);
  isi.replaceChildren(
    ...bagian("Dapat dikutip", "Dipakai sebagai dasar jawaban.", daftar.filter((r) => r.citable)),
    ...bagian("Tidak dikutip", "Sudah dicabut atau statusnya belum diperiksa, jadi tidak dipakai untuk menjawab.",
      daftar.filter((r) => !r.citable)));
}

hitung();
muatPeraturan();
