# Progres PaySim

Catatan antar sesi. Perbarui di commit yang sama dengan task yang diselesaikan.

## Status

- **Selesai:** T0.1, T0.2, T0.3 (folder Claude dan repo Juna)
- **Berikutnya:** T0.4 (koneksi PostgreSQL lewat pgx pool + Redis)
- **Repo Juna:** `git@github.com:itujun/payment-gateway-simulator.git`, branch `main`, sudah di-push lewat SSH
- **Lingkungan:** Docker sudah berjalan; `golangci-lint` dan `swag` dipasang saat dibutuhkan

## Sinkronisasi

Juna boleh mengubah kode saat mengetik ulang, jadi repo Juna adalah acuan untuk kode yang sudah diketik.

- **Awal sesi:** jalankan `diff -r payment-gateway-simulator-claude/backend payment-gateway-simulator/backend` dari folder induk (hanya membaca). Laporkan perbedaannya dan samakan folder Claude sebelum task baru. Salah ketik jangan ikut disalin; beri tahu Juna.
- **Akhir task:** perbarui file ini, commit di folder Claude, lalu ingatkan Juna menyalin `docs/` dan `CLAUDE.md`, commit, dan push.
- **Terakhir dicek (T0.3):** `backend/` kedua folder identik.

## Pemahaman Juna

- **T0.3:** sudah membahas port, timeout server, pemisahan `main`/`run`/`serve`, sinyal, context, channel, goroutine, `select`, `httptest`, dan `-race`. Juna suka penjelasan singkat dengan analogi.

## Riwayat Sesi

| Task | Hasil | Catatan |
|---|---|---|
| T0.1 | Monorepo, `.gitignore`, dan dokumen selaras | Rekomendasi desain Lev disetujui Juna; lihat tabel Keputusan |
| T0.2 | Go module dan kerangka package di `backend/` | `go build`, `go vet`, dan `go test` lolos |
| T0.3 | Config, Gin router, `GET /api/v1/health`, graceful shutdown | Test lolos dengan `-race`; Juna mengetik ulang dan mengganti respons health menjadi `{"status":"OK"}` |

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
| `SetTrustedProxies(nil)` sementara | Client tidak bisa memalsukan IP; diganti `TRUSTED_PROXIES` di T4.2 |

## Isu Terbuka

- Konfirmasi format signature Midtrans ke dokumentasi resmi (T1.12).
- VPS dan domain dibutuhkan sebelum T4.6.
- Juna belum mengonfirmasi uji server sungguhan T0.3 (`curl` health, `Ctrl+C`, dan fail fast). Tanyakan di awal T0.4.
- T0.7: set `stop_grace_period: 20s` di compose. `docker stop` default hanya menunggu 10 detik, lebih pendek dari `shutdownTimeout` 15 detik.
