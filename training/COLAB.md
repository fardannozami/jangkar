# Fine-tuning Qwen3-4B di Google Colab T4

Panduan ini melatih `Qwen3-4B`, model bawaan Jangkar, dengan QLoRA 4-bit di GPU T4 gratis.
Yang dilatih adalah **perilaku**: menjawab hanya dari pasal yang diberikan, mengutip persis,
dan menolak kalau pasalnya tidak menjawab. Isi hukumnya tetap berasal dari database.

Ada tiga cara. Semuanya memakai skrip yang sama, `training/train.py`.

| Cara | Cocok untuk |
| --- | --- |
| **A. Notebook di browser** | Pertama kali mencoba, tanpa memasang apa pun |
| **B. Colab CLI** | Menjalankan semuanya dari terminal, atau oleh agent seperti Claude Code |
| **C. Colab MCP** | Agent membantu Anda di notebook yang sedang terbuka |

> Percobaan pertama (25 Desember 2026) selesai dalam 1 jam 44 menit, tetapi hasilnya **lebih
> buruk** dari `qwen3:4b` bawaan, karena data latihannya hanya dari templat. Lihat
> [hasilnya](README.md#result). Perbaiki datanya dulu sebelum melatih lagi.

## 1. Buat data latihan (semua cara)

Di laptop, dari folder repo:

```sh
go run ./cmd/jangkar dataset -manifest corpus/manifest.json -val "PM 45 Tahun 2021" -out data/
```

Hasilnya `data/train.jsonl` dan `data/val.jsonl`. Supaya hasilnya lebih baik dari percobaan
pertama, tambahkan contoh buatan sendiri dengan format yang sama: pertanyaan nyata, jawaban
yang butuh dua pasal atau lebih, dan penolakan untuk pasal yang mirip tetapi tidak menjawab. Peraturan pada `-val` tidak dipakai
melatih, hanya untuk mengukur. Pertanyaan di `eval/golden.jsonl` otomatis dikeluarkan;
jangan menambahkannya sendiri, karena nilai evaluasi jadi tidak ada artinya.

Baca beberapa contoh sebelum lanjut:

```sh
shuf -n 3 data/train.jsonl | jq -r '.messages[1,2].content'
```

## 2A. Notebook di browser

1. Buka <https://colab.research.google.com/github/fardannozami/jangkar/blob/main/training/finetune.ipynb>.
2. Pilih **Runtime → Change runtime type → T4 GPU → Save**.
3. Di Google Drive, buat folder `jangkar/data`, lalu unggah `train.jsonl` dan `val.jsonl` ke sana.
4. Pilih **Runtime → Run all**, lalu izinkan akses Drive.
5. Lihat keluarannya. `eval_loss` seharusnya turun dari nilai `before:`.
6. Biarkan tab terbuka. Kalau terputus, ulangi **Run all**: latihan lanjut dari checkpoint
   terakhir di Drive.
7. Setelah selesai, unduh `jangkar-qwen3-4b.gguf` dan `Modelfile` dari `jangkar/out` di Drive
   ke satu folder di laptop, misalnya `out/`.

## 2B. Colab CLI

CLI resmi Google ([google-colab-cli](https://github.com/googlecolab/google-colab-cli)) untuk
Linux dan macOS. Pasang dan login sekali saja:

```sh
uv tool install google-colab-cli
colab sessions          # tampilkan tautan login, lalu tempel kodenya
```

Lalu satu perintah untuk menyewa T4, melatih, mengekspor, mengunduh, dan melepas GPU:

```sh
sh training/colab.sh data out
```

Uji singkat lebih dulu: `sh training/colab.sh data coba --max-steps 2 --max-val 4`.
Koneksi putus atau laptop tertidur sebentar tidak masalah: latihan tetap jalan di Colab.
Jalankan perintah yang sama lagi untuk melanjutkan pemantauan. Untuk membatalkan dan melepas
GPU: `colab stop -s jangkar`. Izin login-nya luas (Colab, Google Cloud, sebagian Drive);
cabut dengan `colab logout` kalau sudah selesai.

## 2C. Colab MCP

[colab-mcp](https://github.com/googlecolab/colab-mcp), juga dari Google, menghubungkan agent
di laptop ke notebook yang terbuka di browser:

```sh
claude mcp add colab-mcp -- uvx git+https://github.com/googlecolab/colab-mcp
```

Buka notebook dari langkah 2A, pilih T4, lalu minta agent menjalankan selnya. Tab browser
harus tetap terbuka. Untuk latihan panjang, cara B lebih sederhana.

## 3. Pasang di Ollama

```sh
docker compose cp out/. ollama:/tmp/jangkar
docker compose exec -w /tmp/jangkar ollama ollama create jangkar-qwen3-4b -f Modelfile
```

## 4. Bandingkan sebelum dipakai

```sh
CHAT_MODEL=qwen3:4b go run ./cmd/jangkar eval -out base.json
CHAT_MODEL=jangkar-qwen3-4b go run ./cmd/jangkar eval -out tuned.json
```

Pakai model baru hanya kalau `citation_accuracy` atau `answer_rate` naik **dan**
`refusal_accuracy` tidak turun. Kalau lolos, isi `CHAT_MODEL=jangkar-qwen3-4b` di `.env`.
Kalau tidak, tetap pakai `qwen3:4b`.

## Kalau ada masalah

| Gejala | Yang dilakukan |
| --- | --- |
| Tidak dapat GPU | Jatah gratis terbatas dan berubah-ubah. Coba lagi beberapa jam kemudian. |
| `CUDA out of memory` | Turunkan `--max-len`, misalnya 2048. Contoh yang lebih panjang dibuang. |
| Sesi terputus | Cara A lanjut dari checkpoint di Drive. Cara B: jalankan perintahnya lagi; kalau Colab sudah menghapus sesinya, latihan mulai dari awal. |
| `eval_loss` naik lagi | Model mulai menghafal. Jangan menambah `--epochs`. |
| Mau model lain | `--model Qwen/Qwen3-8B` mungkin muat di T4, tetapi belum diuji, dan terlalu berat untuk laptop dengan GPU 4 GB. |
