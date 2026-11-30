# Tasks: PayWaySim

*Breakdown pekerjaan dari [PRD PayWaySim](https://claude.ai/artifact/7GiKc85zbaHJ93t2CSok6c), per fase. Urutan baris adalah urutan pengerjaan. ID tetap dipertahankan, jadi task yang dimajukan bisa muncul di fase lain (mis. T2.5 di Fase 1).*

**Ukuran (estimasi kasar, bisa beda tergantung jam terbang):** S = beberapa jam · M = ±1 hari kerja · L = beberapa hari

---

## Fase 0 — Scaffolding, CI/CD, Skeleton Database

*11 task — fondasi project sebelum fitur apa pun ditulis.*

| ID | Task | Ukuran |
|---|---|---|
| T0.1 | Init monorepo (`backend/` + `frontend/`) | S |
| T0.2 | Setup Go module + struktur folder Clean Architecture (`cmd/`, `internal/{handler,usecase,repository,domain}`, `pkg/`) | S |
| T0.3 | Setup Gin base server + endpoint health check | S |
| T0.4 | Setup koneksi PostgreSQL (pgx pool) + Redis | S |
| T0.5 | Setup `golang-migrate` + migration skeleton awal (tabel users, wallets, merchants) | S |
| T0.6 | Setup structured logging (zap) + middleware request ID | S |
| T0.7 | Docker multi-stage Dockerfile + `docker-compose.yml` (app + postgres + redis) untuk dev lokal | M |
| T0.8 | Setup GitHub Actions CI (lint → test → build) | M |
| T0.9 | Setup Vite + React + TypeScript + Tailwind v4 + shadcn/ui | S |
| T0.10 | Setup linter (oxlint) + Prettier di frontend, plus job CI frontend | S |
| T0.11 | README awal (cara menjalankan lokal) | S |

## Fase 1 — Auth + Wallet Inti

*21 task — fondasi identitas & saldo, termasuk integrasi Midtrans Sandbox. T4.2, T4.5, dan T2.5 dimajukan ke sini. T4.6 dan T4.7 sempat dimajukan, lalu dikembalikan ke Fase 4; webhook Midtrans memakai URL publik ngrok ke backend lokal.*

| ID | Task | Ukuran |
|---|---|---|
| T1.1 | Domain model `User` + `Merchant` | S |
| T1.2 | Endpoint register (user & merchant) dengan hashing Argon2id | S |
| T1.3 | Endpoint login — generate access + refresh token (JWT) | M |
| T1.4 | Refresh token rotation + endpoint refresh | M |
| T1.5 | Middleware JWT auth + RBAC per role | M |
| T4.2 | Rate limiting middleware + `routePolicy` (dimajukan: wajib untuk setiap route) | S |
| T4.5 | Dokumentasi API (OpenAPI/Swagger via swaggo) (dimajukan: wajib untuk setiap route) | S |
| T1.6 | Endpoint logout (revoke refresh token) | S |
| T1.7 | Unit test alur auth | M |
| T1.8 | Domain model `Wallet` + `Transaction` (ledger) | S |
| T1.9 | Endpoint get balance | S |
| T2.5 | Middleware/util Idempotency-Key (dimajukan: dibutuhkan transfer) | M |
| T1.10 | Endpoint transfer P2P — atomik dengan row-level locking / DB transaction | L |
| T1.11 | Test konkurensi eksplisit untuk transfer (N goroutine bersamaan dari saldo sama) | M |
| T1.16 | Endpoint "Top-up Simulasi Instan" (jalur cadangan demo, di balik feature flag) | S |
| T1.17 | Endpoint riwayat transaksi (paginated + filter tipe/tanggal) | S |
| T1.18 | Integration test wallet dengan testcontainers-go | M |
| T1.12 | Setup akun developer Midtrans + baca dokumentasi Snap API + tunnel ngrok untuk webhook lokal | S |
| T1.13 | Tabel `topups` + endpoint create top-up transaction (panggil Snap API Midtrans) | M |
| T1.14 | Endpoint webhook receiver dari Midtrans + verifikasi signature | M |
| T1.15 | Logic credit saldo setelah webhook Midtrans terverifikasi (atomik, aman dari notifikasi ganda) | M |

## Fase 2 — Merchant Payment API, Webhook, Refund, Panel Backend

*16 task — inti "provider" dari PayWaySim ke merchant-nya sendiri, plus API untuk panel merchant & admin.*

| ID | Task | Ukuran |
|---|---|---|
| T2.1 | Domain model `PaymentRequest` (invoice) | S |
| T2.13 | Middleware autentikasi API key + generate/rotate API key | M |
| T2.2 | Endpoint create payment request (merchant, dengan TTL configurable) | M |
| T2.3 | Job/scheduler auto-expire invoice yang lewat TTL | M |
| T2.14 | Endpoint detail invoice untuk halaman checkout | S |
| T2.4 | Endpoint checkout — bayar invoice pakai saldo wallet (atomik: debit user, credit balance merchant; baris outbox `webhook_logs` ditambahkan ke transaction yang sama di T2.7) | L |
| T2.6 | Implementasi HMAC-SHA256 signing dengan secret per merchant (terenkripsi di DB) | S |
| T2.15 | Perlindungan SSRF untuk `callback_url` (validasi input + guard saat dial) | M |
| T2.7 | Worker pool + outbox scanner untuk pengiriman webhook asinkron (termasuk migration `webhook_logs` dan INSERT outbox di transaction checkout T2.4) | L |
| T2.8 | Retry + exponential backoff webhook gagal, catat status di `WebhookLog` | M |
| T2.9 | Domain model `Refund` | S |
| T2.10 | Endpoint create refund (merchant-initiated, validasi status "paid") | M |
| T2.11 | Logic refund atomik (debit balance merchant, credit wallet user) + webhook `refund.succeeded`/`failed` | L |
| T2.16 | Endpoint dashboard merchant (daftar payment, balance, riwayat refund, ubah callback URL) | M |
| T2.17 | Endpoint admin (transaksi, kelola user/merchant, log webhook + retry manual) | L |
| T2.12 | Unit + integration test: payment, webhook delivery, refund, idempotency | L |

## Fase 3 — Frontend

*12 task — satu React app, tampilan berbeda per role.*

| ID | Task | Ukuran |
|---|---|---|
| T3.1 | Setup routing + layout per role (RBAC di sisi FE) | M |
| T3.2 | Halaman login/register | S |
| T3.3 | Dashboard User — saldo, tombol top-up (2 jalur), riwayat transaksi | M |
| T3.4 | Flow top-up — integrasi Snap.js/redirect Midtrans + halaman status | M |
| T3.5 | Flow transfer P2P | S |
| T3.6 | Halaman checkout invoice (bayar payment request merchant) | M |
| T3.7 | Dashboard Merchant — API key, callback URL, daftar payment request, balance | M |
| T3.8 | Form create payment request dari UI merchant | S |
| T3.9 | Aksi refund dari sisi merchant (UI) | S |
| T3.10 | Dashboard Admin — semua transaksi, kelola user/merchant, log webhook + retry manual | L |
| T3.11 | Integrasi TanStack Query untuk semua data-fetching + error/loading states | M |
| T3.12 | Validasi form dengan Zod, konsisten dengan validasi backend | S |

## Fase 4 — Hardening

*7 task — siap production & siap didemokan. T4.2 dan T4.5 sudah dikerjakan di Fase 1. Deploy (T4.6, T4.7) dikerjakan setelah semua fitur selesai dan sebelum README final, karena README butuh link demo.*

| ID | Task | Ukuran |
|---|---|---|
| T4.1 | Naikkan test coverage di area kritis (wallet, refund, idempotency) — review gap | M |
| T4.3 | Load/concurrency test terdokumentasi (50–100 concurrent transfer/refund) | M |
| T4.4 | Setup observability (zap terstruktur, opsional Grafana Loki seperti project RBAC) | M |
| T4.6 | Deployment ke VPS — provisioning, domain, TLS (Caddy) | M |
| T4.7 | CI/CD deploy pipeline (build image → push → deploy) | M |
| T4.8 | README final — rationale arsitektur, cara demo, akun contoh | S |
| T4.9 | Review akhir terhadap Definition of Done di PRD | S |

---

**Total: 67 task di 5 fase.**
