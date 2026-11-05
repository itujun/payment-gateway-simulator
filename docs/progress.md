# Progres PaySim

Catatan antar sesi. Perbarui di commit yang sama dengan task yang diselesaikan.

## Status

- **Selesai:** T0.1
- **Berikutnya:** T0.2 (Go module + struktur folder Clean Architecture)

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

## Isu Terbuka

- Konfirmasi format signature Midtrans ke dokumentasi resmi (T1.12).
- VPS dan domain dibutuhkan sebelum T4.6.
