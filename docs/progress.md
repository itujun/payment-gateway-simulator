# Progres PayWaySim

Catatan antar sesi. Perbarui di commit yang sama dengan task yang diselesaikan.

## Status

- **Selesai:** T0.1, T0.2, T0.3, T0.4 (folder Claude dan repo Juna)
- **Berikutnya:** T0.5 (`golang-migrate` + migration skeleton)
- **Repo Juna:** `git@github.com:itujun/payment-gateway-simulator.git`, branch `main`, sudah di-push lewat SSH
- **Lingkungan:** Docker sudah berjalan; `golangci-lint` dan `swag` dipasang saat dibutuhkan

## Sinkronisasi

Juna boleh mengubah kode saat mengetik ulang, jadi repo Juna adalah acuan untuk kode yang sudah diketik.

- **Awal sesi:** jalankan `diff -r payment-gateway-simulator-claude/backend payment-gateway-simulator/backend` dari folder induk (hanya membaca). Laporkan perbedaannya dan samakan folder Claude sebelum task baru. Salah ketik jangan ikut disalin; beri tahu Juna.
- **Akhir task:** perbarui file ini, commit di folder Claude, lalu ingatkan Juna menyalin `docs/` dan `CLAUDE.md`, commit, dan push.
- **Terakhir dicek (T0.4):** `backend/`, `docker-compose.yml`, dan `.env.example` kedua folder identik.
- **Compose:** `name` dan `container_name` sama di kedua folder, jadi keduanya memakai container dan volume yang sama. Jangan jalankan `docker compose down -v` dari folder Claude tanpa izin Juna; untuk uji, pakai container yang sudah hidup.

## Pemahaman Juna

- **T0.3:** sudah membahas port, timeout server, pemisahan `main`/`run`/`serve`, sinyal, context, channel, goroutine, `select`, `httptest`, dan `-race`. Juna suka penjelasan singkat dengan analogi.
- **T0.4:** sudah membahas `Ping` pada pool lazy, kebocoran password di error, `ReadinessCheck` sebagai fungsi, dan env terminal yang basi setelah `.env` berubah (`source` ulang).

## Riwayat Sesi

| Task | Hasil | Catatan |
|---|---|---|
| T0.1 | Monorepo, `.gitignore`, dan dokumen selaras | Rekomendasi desain Lev disetujui Juna; lihat tabel Keputusan |
| T0.2 | Go module dan kerangka package di `backend/` | `go build`, `go vet`, dan `go test` lolos |
| T0.3 | Config, Gin router, `GET /api/v1/health`, graceful shutdown | Test lolos dengan `-race`; Juna mengetik ulang, mengganti respons health menjadi `{"status":"OK"}`, dan mengonfirmasi uji `curl`, `Ctrl+C`, serta fail fast |
| T0.4 | pgx pool, client Redis, `GET /api/v1/ready`, compose minimal, `.env.example` | Test lolos dengan `-race`; uji binary: `/ready` 503 saat Redis/PostgreSQL mati dan pulih sendiri, `/health` tetap 200, fail fast, SIGTERM exit 0; Juna mengonfirmasi test lolos dan `/ready` 200, mengganti kredensial compose menjadi `paywaysim`, menambah `name` serta `container_name`, dan menguji `/ready` 503 saat Redis mati serta server gagal start tanpa Redis |

## Keputusan

| Keputusan | Alasan |
|---|---|
| Monorepo `backend/` + `frontend/` | Reviewer cukup membuka satu link; dokumen dan CI di satu tempat |
| Go 1.27.3 lewat `go` directive di `go.mod` | Sesuai dokumen; toolchain diunduh otomatis, tanpa mengganti Go di sistem |
| Repo Juna yang di-push, folder ini git lokal | Riwayat commit di GitHub adalah kerja Juna; `git diff` di sini jadi panduan per task |
| Outbox di `webhook_logs` | Webhook tidak hilang bila server crash setelah `COMMIT` |
| `FOR NO KEY UPDATE` untuk lock saldo | Tidak memblokir pengecekan foreign key |
| Tabel `topups` | Notifikasi Midtrans ganda tidak mengkredit saldo dua kali |
| Secret webhook per merchant, terenkripsi | Sesuai PRD; nilai asli dibutuhkan untuk signing, jadi tidak bisa di-hash |
| API key tampil sekali, simpan prefix, bisa rotate | Yang disimpan hanya hash |
| Prefix route `/api/v1` | Konsisten dengan Caddy dan memberi ruang versi API |
| Module `github.com/itujun/payment-gateway-simulator/backend` | Sesuai lokasi repo GitHub; `go.mod` berada di `backend/` |
| Package `handler/http` bernama `httphandler` | Tidak bentrok dengan `net/http` |
| Folder `pkg/` tidak dibuat | Opsional di arsitektur; dibuat bila ada kode yang benar-benar dipakai proyek lain |
| Sub-package usecase dibuat saat fiturnya dikerjakan | Tidak ada package kosong tanpa fungsi |
| `log` standar sementara di `main.go` | Diganti zap di T0.6 |
| `/health` (proses hidup) dipisah dari `/ready` (PostgreSQL + Redis) | DB mati tidak membuat app dianggap rusak dan di-restart terus; disetujui Juna |
| `docker-compose.yml` minimal dibuat di T0.4 | T0.4 dan T0.5 butuh infra hidup; disetujui Juna, service app tetap di T0.7 |
| `DATABASE_URL` dan `REDIS_URL` wajib, gagal startup bila tidak terjangkau | Fail fast; ukuran pool diatur lewat `pool_max_conns` di `DATABASE_URL` bila perlu |
| `.env` dimuat lewat shell, tanpa godotenv | Tidak perlu dependency; aplikasi tetap membaca environment biasa |
| Error parse `REDIS_URL` tidak dibungkus | Error aslinya memuat password; dikunci oleh test |
| Nama proyek PayWaySim (kode `paywaysim`) | Nama PaySim sudah dipakai; path module dan nama repo tidak mengandung nama itu, jadi tetap |
| `redis:8-alpine` | Versi terbaru yang dipakai sejak T0.4; disetujui Juna |
| `SetTrustedProxies(nil)` sementara | Client tidak bisa memalsukan IP; diganti `TRUSTED_PROXIES` di T4.2 |

## Isu Terbuka

- Konfirmasi format signature Midtrans ke dokumentasi resmi (T1.12).
- VPS dan domain dibutuhkan sebelum T4.6.
- T0.7: `docker-compose.yml` sudah ada (postgres + redis); tinggal tambah service app. Kredensial `paywaysim` di compose hanya untuk lokal.
- T0.7: set `stop_grace_period: 20s` di compose. `docker stop` default hanya menunggu 10 detik, lebih pendek dari `shutdownTimeout` 15 detik.
