# Desain Arsitektur: PayWaySim

*Dokumen perencanaan terakhir — menerjemahkan [PRD](https://claude.ai/artifact/7GiKc85zbaHJ93t2CSok6c), [Tasks](https://claude.ai/artifact/HhDpxGWL4BCRttPMjGQ2LM), dan [Database Design](https://claude.ai/artifact/2G2FGyhXRCptY6uRJ3u9VM) jadi blueprint siap-eksekusi. Setelah ini, lanjut langsung ke Tasks Fase 0.*

---

## 1. Gambaran Umum Sistem

```mermaid
flowchart TB
    Browser["Browser — React SPA"]
    Caddy["Caddy — reverse proxy + TLS + static files"]
    API["Go API (Gin)"]
    Worker["Worker Pool (goroutines)"]
    PG[("PostgreSQL 18")]
    Redis[("Redis")]
    Midtrans["Midtrans Sandbox"]
    Merchant["Callback URL Merchant"]

    Browser --> Caddy
    Caddy -->|"/api/*"| API
    Caddy -->|static assets| Browser
    API --> PG
    API --> Redis
    API -->|create transaction| Midtrans
    Midtrans -->|webhook notifikasi| API
    Worker -->|klaim job outbox| PG
    Worker --> Merchant
```

Satu binary Go (`backend/`) menjalankan HTTP server (Gin) **dan** worker pool dalam proses yang sama — cukup untuk skala portofolio, tanpa kompleksitas orkestrasi proses terpisah. Caddy di depan menangani TLS otomatis, reverse proxy ke API, dan menyajikan build statis frontend.

## 2. Keputusan Arsitektur Kunci

| Keputusan | Pilihan | Alasan |
|---|---|---|
| Data access layer | **sqlc + pgx/v5** (bukan GORM) | Riset awal menempatkan ini sebagai opsi "lebih senior" — dan proyek ini secara spesifik dibangun untuk membuktikan pemahaman SQL/locking yang eksplisit (Database Design Bagian 5). Query mentah lewat sqlc membuat pola `SELECT ... FOR NO KEY UPDATE` transparan, bukan tersembunyi di balik method chaining ORM. |
| Background job | Goroutine pool **dalam binary API yang sama** | Skala portofolio tidak butuh proses worker terpisah. Struktur kode tetap dipisah (`internal/worker/`) supaya gampang diekstrak jadi binary sendiri kalau suatu saat perlu. |
| Struktur repo | Monorepo: `backend/` + `frontend/` | Reviewer cukup membuka satu link; dokumen dan CI berada di satu tempat. |
| Penyajian frontend | Caddy sajikan static build, bukan `embed` di binary Go | Frontend dan backend tetap bisa di-build serta di-deploy terpisah. |
| Pengiriman webhook | Transactional outbox di `webhook_logs` | Job ditulis di transaksi yang sama dengan pembayaran, jadi crash setelah `COMMIT` tidak menghilangkan webhook. |
| Versi API | Prefix `/api/v1` | Ruang untuk perubahan breaking tanpa memutus integrasi merchant. |
| Container registry | GitHub Container Registry (ghcr.io) | Gratis, terintegrasi langsung dengan GitHub Actions yang sudah jadi bagian workflow CI/CD. |

## 3. Struktur Folder Backend

Clean Architecture — dependency selalu mengarah **ke dalam**: `domain` tidak bergantung pada apa pun di luar dirinya; `usecase` hanya bergantung pada interface di `domain`; `repository` mengimplementasikan interface `domain`; `handler` bergantung pada `usecase`. Kalau ada baris kode di `domain/` yang meng-import `internal/handler` atau library HTTP, itu tandanya arahnya salah.

```
backend/
├── cmd/api/main.go            # load config, wire dependency, start server + worker
├── internal/
│   ├── config/                # load & validasi env var (fail fast kalau ada yang kosong)
│   ├── logger/                # setup zap + logger per request lewat context
│   ├── password/              # hash & verifikasi password Argon2id (format PHC)
│   ├── ratelimit/             # aturan jatah request + hitungan GCRA di Redis (redis_rate)
│   ├── idempotency/           # catatan Idempotency-Key di Redis (skrip Lua), request hash, reference_id UUIDv5
│   ├── webhooksig/            # tanda tangan webhook ke merchant: PayWaySim-Signature (HMAC-SHA256 + timestamp)
│   ├── webhookevent/          # isi webhook ke merchant (kontrak JSON): data per jenis event + amplop
│   ├── netguard/              # alamat yang tidak boleh dituju webhook (SSRF): BlockedAddr, BlockedHost
│   ├── testdb/                # PostgreSQL asli untuk integration test (testcontainers-go, build tag integration)
│   ├── testredis/             # Redis asli untuk integration test (testcontainers-go, build tag integration)
│   ├── domain/                # entities + interface repository (User, Wallet, Merchant, ...)
│   ├── usecase/                # business logic: auth/, wallet/, payment/, refund/, webhook/
│   ├── repository/
│   │   ├── postgres/           # implementasi interface domain (pakai sqlc-generated code)
│   │   │   └── sqlcgen/        # kode hasil sqlc generate (jangan diedit manual)
│   │   └── redis/              # client Redis bersama (dipakai ratelimit dan idempotency)
│   ├── handler/http/            # Gin handler + request/response DTO
│   ├── middleware/               # auth, RBAC, idempotency, rate limit, request-id/logging
│   ├── worker/                    # webhook delivery pool, invoice-expiry ticker
│   └── external/
│       ├── midtrans/               # klien Snap API
│       └── webhookhttp/            # pengirim webhook ke merchant, IP diperiksa saat dial (SSRF)
├── db/
│   ├── migrations/                 # file golang-migrate (urutan sesuai Database Design Bagian 7)
│   └── queries/                    # *.sql sumber untuk sqlc generate
├── pkg/                              # utilitas yang aman diimpor proyek lain (opsional)
├── sqlc.yaml
├── Dockerfile
└── go.mod
```

`docker-compose.yml` (dev lokal: app + postgres + redis) dan `.github/workflows/ci.yml` berada di root monorepo.

## 4. Alur Request Kunci

Semua path di bawah memakai prefix `/api/v1`.

**Transfer P2P** — `POST /wallet/transfer`
1. Handler validasi input, middleware cek `Idempotency-Key` di Redis.
2. Usecase `BEGIN`, kunci kedua wallet dalam urutan ID konsisten (Database Design Bagian 5), update saldo, `INSERT` dua baris `transactions`.
3. `COMMIT`, simpan response ke Redis idempotency store, kembalikan ke client.

**Top-up via Midtrans**
1. User pilih nominal top-up di frontend.
2. Usecase memanggil `external/midtrans` untuk membuat Snap transaction, dapat `redirect_url`.
3. Frontend redirect user ke halaman pembayaran Midtrans Sandbox.
4. Midtrans mengirim webhook ke `POST /webhooks/midtrans` setelah user "bayar".
5. Handler verifikasi signature Midtrans → usecase `BEGIN`, kunci wallet, `UPDATE` saldo, `INSERT transactions`, `COMMIT`.

**Pembayaran Invoice Merchant + Pengiriman Webhook** (paling banyak moving part, lihat diagram)

```mermaid
sequenceDiagram
    participant U as Browser
    participant API as Go API
    participant DB as PostgreSQL
    participant W as Worker Pool
    participant M as Callback URL Merchant

    U->>API: POST /payments/{id}/pay
    API->>DB: BEGIN; kunci invoice, wallet, merchant (FOR NO KEY UPDATE)
    API->>DB: UPDATE wallet & balance merchant; INSERT transactions
    API->>DB: UPDATE payment_requests SET status='paid'
    API->>DB: INSERT webhook_logs (status='pending'); COMMIT
    API-->>U: 200 OK
    W->>DB: klaim job jatuh tempo (FOR UPDATE SKIP LOCKED)
    W->>M: POST callback_url (payload + HMAC signature)
    alt merchant respons 2xx
        M-->>W: 200 OK
        W->>DB: UPDATE webhook_logs SET status='delivered'
    else gagal / timeout
        M-->>W: error/timeout
        alt masih ada sisa percobaan
            W->>DB: status='retrying', next_retry_at=now+backoff
            Note over W: diambil ulang worker yang sama saat jatuh tempo (Bagian 5)
        else percobaan ke-WEBHOOK_MAX_ATTEMPTS
            W->>DB: status='failed'
        end
    end
```

Isi webhook (T2.7, package `webhookevent`): `webhook_logs.payload` hanya menyimpan bagian `data` event, ditulis repository `Checkout` di transaction pembayaran (`payment.succeeded`: `payment_id`, `merchant_id`, `amount` teks, `currency`, `status`, `description`, `paid_at` UTC). Amplop `{ "id", "type", "created_at", "data" }` disusun worker saat mengirim dari kolom baris yang sama (`webhookevent.Envelope`, JSON dirapatkan), jadi `id` = `webhook_logs.id` dari `uuidv7()`. Header yang dikirim: `PayWaySim-Signature`, `PayWaySim-Event-Id` (= `id`, untuk membuang kiriman ganda), `PayWaySim-Event-Type`.

Pengiriman (T2.7c, `usecase/webhook.Service.DeliverDue`): satu putaran = klaim satu batch (`ClaimDueWebhooks`, lease) → kirim dengan semaphore `concurrency` → simpan hasil per event dengan ctx yang tidak ikut batal saat shutdown. Hasil: 2xx → `delivered`; error yang membungkus `domain.ErrWebhookTargetInvalid` (URL rusak, alamat diblokir SSRF), body rusak, atau secret yang tidak bisa dibuka → `failed` tanpa retry (dua yang terakhir tanpa mengirim apa pun); selain itu (3xx, 4xx, 5xx, timeout, koneksi gagal) → `retrying` dengan exponential backoff (T2.8): percobaan ke-n yang gagal dijadwalkan `WEBHOOK_RETRY_BASE·2^(n-1)` ±20% jitter (bawaan sekitar 30 dtk, 1 mnt, 2 mnt, 4 mnt), dan percobaan ke-`WEBHOOK_MAX_ATTEMPTS` (bawaan 5) yang gagal → `failed` dengan alasan terakhir di `last_error`. Keputusan ini di `Service.retryOrFail`; `attempt_count` (naik saat klaim) adalah nomor percobaannya. `ErrWebhookLeaseLost` bukan error putaran.

Tanda tangan webhook (T2.6, package `webhooksig`, pola Stripe): header `PayWaySim-Signature: t=<unix detik>,v1=<hex HMAC-SHA256(secret, "<t>." + body)>`. Secret = webhook secret merchant (`whsec_...`), dibuka dari `merchants.webhook_secret_encrypted` lewat `credential.Issuer.DecryptWebhookSecret` tepat sebelum dikirim. Body ditandatangani persis seperti byte yang dikirim. Merchant memverifikasi dengan menghitung ulang HMAC dari body mentah, membandingkan constant-time, lalu menolak `t` yang berselisih lebih dari 5 menit dari jamnya (anti-replay). Boleh ada beberapa `v1` (cadangan rotasi secret) dan key lain diabaikan.

Poin penting: API merespons ke user **segera setelah pembayaran tercatat**, tanpa menunggu webhook terkirim ke merchant — pengiriman webhook terjadi asinkron lewat worker pool supaya endpoint merchant yang lambat/down tidak pernah memperlambat respons ke pengguna.

## 5. Background Workers

- **Webhook delivery** (T2.7d, mengikuti PaySim; menggantikan rencana awal "pool membaca channel yang diisi scanner") — satu job `worker.WebhookDelivery` di `worker.Run`: setiap putaran memanggil `webhook.Service.DeliverDue(ctx, WEBHOOK_WORKERS, WEBHOOK_WORKERS)`, yaitu klaim satu batch dari tabel (`FOR NO KEY UPDATE SKIP LOCKED` + lease `WEBHOOK_TIMEOUT + 15 dtk`) lalu kirim semuanya bersamaan dengan semaphore. Tidak ada channel in-memory; sumber kebenarannya tabel. Putaran dimulai setiap `WEBHOOK_POLL_INTERVAL` (bawaan 5 dtk), atau langsung saat `worker.Signal` dibunyikan: oleh checkout yang berhasil (`payment.Config.Paid`, sesudah COMMIT) dan oleh job sendiri bila batch penuh. Batas waktu putaran `WEBHOOK_TIMEOUT + 5 dtk`. Sukses → `delivered`; gagal → `retrying` dengan exponential backoff `WEBHOOK_RETRY_BASE·2^(n-1)` ±20% (T2.8), percobaan ke-`WEBHOOK_MAX_ATTEMPTS` gagal → `failed` (tetap terlihat di admin panel, US5.2).
- **Invoice-expiry scanner** — goroutine ticker serupa, tandai `payment_requests` yang `status = 'pending'` dan lewat `expires_at` jadi `status = 'expired'`. Dibuat di T2.3: `worker.Run` (job generik: putaran pertama saat start, lalu tiap interval, timeout per putaran, error dicatat lalu diulang, menunggu putaran berjalan saat shutdown) + job `PaymentExpiry` → `payment.Service.ExpireDue` (batch diulang sampai tidak penuh, satu titik waktu per putaran) → satu `UPDATE` per batch dengan subquery `FOR NO KEY UPDATE SKIP LOCKED`, sehingga invoice yang sedang dikunci checkout dilewati, bukan ditunggu. Bawaan tiap 1 menit, 500 invoice per batch (`PAYMENT_EXPIRY_INTERVAL`, `PAYMENT_EXPIRY_BATCH_SIZE`). Checkout tetap memeriksa `expires_at` sendiri karena scanner bisa terlambat. `main.go` membatalkan ctx lalu menunggu worker sebelum pool database ditutup.
- Semua goroutine ini didaftarkan ke `context` yang sama dengan HTTP server, supaya `graceful shutdown` (NFR di PRD) menunggu job yang sedang berjalan selesai dulu sebelum proses benar-benar berhenti.

## 6. Struktur Folder Frontend

```
frontend/
├── src/
│   ├── routes/                 # halaman per role: user/, merchant/, admin/
│   ├── components/              # komponen reusable (shadcn/ui)
│   ├── features/                 # per fitur: wallet/, payment/, refund/
│   │   └── wallet/{api.ts, types.ts, components/}
│   ├── lib/
│   │   ├── auth.ts               # token storage, refresh-token flow
│   │   └── api-client.ts          # wrapper fetch/axios + interceptor 401
│   ├── routes.tsx                  # routing + guard berbasis role
│   ├── index.css                   # Tailwind v4 + tema shadcn (config di CSS, tanpa tailwind.config.ts)
│   └── main.tsx
├── components.json                 # config shadcn/ui
└── vite.config.ts                  # plugin Tailwind, alias @/, proxy /api ke Go API saat dev
```

RBAC di sisi frontend (route guard per role) memakai pola yang sama seperti project RBAC sebelumnya — tinggal diterapkan ulang, bukan didesain dari nol.

## 7. Konvensi Error Handling

Satu bentuk response error yang konsisten di semua endpoint:

```json
{ "error": { "code": "INSUFFICIENT_BALANCE", "message": "Saldo tidak mencukupi" } }
```

| Situasi | HTTP Status |
|---|---|
| Input tidak valid | 400 |
| Token tidak valid/kadaluwarsa | 401 |
| Role tidak diizinkan (RBAC) | 403 |
| Resource tidak ditemukan | 404 |
| Idempotency-Key sedang diproses request lain | 409 |
| Pelanggaran aturan bisnis (mis. saldo kurang) | 422 |
| Kesalahan tak terduga | 500 |

## 8. Konfigurasi & Secrets

Semua konfigurasi lewat environment variable, dimuat & divalidasi sekali di `internal/config` saat startup (gagal cepat kalau ada yang kosong, bukan gagal diam-diam di tengah request). Commit `.env.example` sebagai template, **jangan pernah** commit `.env` asli. Secrets yang dibutuhkan: `DATABASE_URL`, `REDIS_URL`, `JWT_SECRET`, `MIDTRANS_SERVER_KEY`, `MIDTRANS_CLIENT_KEY`, `WEBHOOK_SECRET_ENCRYPTION_KEY` (kunci AES-256 untuk secret webhook per merchant). Flag: `ENABLE_SIMULATED_TOPUP`, `ENABLE_API_DOCS`, `TRUSTED_PROXIES`.

## 9. Arsitektur Deployment

Mengacu ke [riset VPS](https://claude.ai/artifact/MHJ5hnzRzuyoGTrUqFrk2U) sebelumnya — satu VPS menjalankan `docker-compose.yml` dengan 4 service: `api`, `postgres`, `redis`, `caddy`.

```
paywaysim.namadomainmu.com {
    handle /api/* {
        reverse_proxy api:8080
    }
    handle {
        root * /srv/frontend
        try_files {path} /index.html
        file_server
    }
}
```

**Alur CI/CD:** push ke `main` → GitHub Actions lint+test+build image → push ke `ghcr.io` → SSH ke VPS → `docker compose pull && docker compose up -d`.

## 10. Langkah Selanjutnya

Keempat dokumen perencanaan (PRD, Tasks, Database Design, Arsitektur) sudah lengkap dan saling terhubung. Langkah berikutnya murni eksekusi: mulai dari **Fase 0** di dokumen Tasks (scaffolding repo, CI/CD, skeleton database) dan jalan berurutan. Kabari saja kalau butuh bantuan waktu eksekusi — mulai dari nulis kode per task, debugging, sampai review sebelum merge.
