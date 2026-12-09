# PayWaySim

[![CI](https://github.com/itujun/payment-gateway-simulator/actions/workflows/ci.yml/badge.svg)](https://github.com/itujun/payment-gateway-simulator/actions/workflows/ci.yml)

[English](README.md) | Bahasa Indonesia

Simulator payment gateway dan e-wallet. User punya wallet dan bisa saling mengirim uang, sedangkan merchant menerima pembayaran lewat API dan mendapat webhook yang ditandatangani. Top-up berjalan lewat Midtrans Sandbox.

> **Status:** tahap awal pengembangan. Fase 0 (kerangka proyek, CI, skema database awal) sudah selesai. Fitur mulai masuk di Fase 1, lihat [docs/tasks-paywaysim.md](docs/tasks-paywaysim.md).

## Tech Stack

| Bagian | Teknologi |
|---|---|
| Backend | Go 1.27, Gin, pgx, go-redis, zap |
| Database | PostgreSQL 18, golang-migrate |
| Cache dan idempotency | Redis 8 |
| Frontend | React 19, TypeScript 7, Vite 8, Tailwind CSS v4, shadcn/ui |
| Tooling | Docker Compose, GitHub Actions, golangci-lint, oxlint, Prettier |

## Struktur Repo

```
backend/    Go API (Clean Architecture: handler -> usecase -> domain <- repository)
frontend/   Aplikasi React
docs/       PRD, arsitektur, desain database, daftar task
```

## Prasyarat

- [Docker](https://docs.docker.com/get-docker/) dengan Docker Compose v2

Hanya untuk development di luar Docker:

- Go 1.27.3 (directive `go` di `backend/go.mod` mengunduhnya otomatis bila Go kamu lebih lama)
- Node.js 24, lihat `frontend/.nvmrc` (dengan nvm: `nvm use` di dalam `frontend/`)
- CLI [`migrate`](https://github.com/golang-migrate/migrate) v4.19.1, untuk menjalankan migration dari host
- [`golangci-lint`](https://golangci-lint.run/) v2.15.0, untuk menjalankan linter backend

## Mulai Cepat (Docker)

Jalankan semua service backend di container:

```bash
git clone https://github.com/itujun/payment-gateway-simulator.git
cd payment-gateway-simulator
docker compose up -d --build
```

Compose menyalakan PostgreSQL dan Redis, menjalankan migration sekali, lalu menyalakan API di `http://localhost:8080`. Cek:

```bash
curl http://localhost:8080/api/v1/health   # {"status":"OK"}, proses berjalan
curl http://localhost:8080/api/v1/ready    # {"status":"OK"}, PostgreSQL dan Redis terjangkau
```

Dokumentasi API interaktif (Swagger UI) ada di <http://localhost:8080/api/docs/>. Login lewat `POST /auth/login`, lalu tempel `Bearer <access_token>` di **Authorize** untuk mencoba route yang wajib login. Untuk mengisi saldo wallet baru, login sebagai `user` lalu panggil `POST /wallet/topup/simulated` dengan header `Idempotency-Key` dan body seperti `{"amount":"50000"}` (butuh `ENABLE_SIMULATED_TOPUP=true`). Untuk top-up lewat halaman pembayaran Midtrans sungguhan, lihat bagian berikutnya.

Untuk melihat frontend, nyalakan dev server (`/api` diteruskan ke port 8080):

```bash
cd frontend
npm install
npm run dev
```

Buka `http://localhost:5173`, daftar sebagai user, lalu login. Halaman **Top-up** (`/user/topup`) menyediakan top-up simulasi dan, bila `MIDTRANS_SERVER_KEY` diisi, top-up Midtrans. Untuk mencoba transfer, daftarkan user kedua, salin nomor wallet-nya dari dashboard, lalu kirim uang dari halaman **Transfer** (`/user/transfer`); ringkasan tampil sebelum apa pun dikirim, dan kiriman ulang setelah jawaban hilang memakai `Idempotency-Key` yang sama, jadi uang tidak pernah berpindah dua kali. Untuk mencoba pembayaran merchant, daftarkan merchant (halaman **Register** punya tab merchant). Dashboard-nya (`/merchant`) menampilkan saldo merchant, prefix API key dengan tombol rotasi (key baru tampil sekali), callback URL bawaan dan webhook secret, serta payment request dan refund dalam dua tab. Buat invoice dari **Buat invoice** (`/merchant/payments/new`: nominal, deskripsi opsional, masa berlaku, dan callback URL bila belum ada bawaan; dikirim dengan `Idempotency-Key`, jadi kiriman ulang tidak pernah membuat invoice kedua), salin tautan bayarnya, buka (`http://localhost:5173/pay/<id>`) sebagai user, lalu tekan **Bayar**. Server merchant melakukan hal yang sama lewat Payment API, `POST /payments` dengan API key. User yang belum login dikembalikan ke invoice setelah login. Kembali di dashboard merchant, invoice yang sudah dibayar punya tombol **Refund**: konfirmasi dengan alasan opsional, lalu seluruh nominal kembali ke wallet pembayar. Refund yang tidak tertutup saldo merchant tercatat gagal, uang tidak berpindah, dan invoice tetap berstatus dibayar.

Matikan semuanya dengan `docker compose down`. Tambahkan `-v` untuk ikut menghapus volume database.

## Top-up lewat Midtrans Sandbox (Opsional)

Top-up sungguhan berjalan lewat Midtrans Sandbox: tidak ada uang asli yang berpindah, tetapi halaman pembayaran, notifikasi, dan signature-nya milik Midtrans sendiri. Saldo baru berubah setelah PayWaySim menerima notifikasi, memeriksa signature-nya, dan menanyakan ulang status pembayaran ke Midtrans.

1. Buat akun Sandbox [Midtrans](https://dashboard.sandbox.midtrans.com) (gratis), lalu isi server key (`SB-Mid-server-...`) di `.env` sebagai `MIDTRANS_SERVER_KEY`.
2. Midtrans harus bisa menjangkau komputermu. Nyalakan tunnel ke port API, misalnya dengan domain statis ngrok:

   ```bash
   ngrok http --url=<domain-kamu>.ngrok-free.dev 8080
   ```

3. Isi `MIDTRANS_NOTIFICATION_URL=https://<domain-kamu>.ngrok-free.dev/api/v1/webhooks/midtrans` di `.env`, lalu jalankan `docker compose up -d` supaya API dinyalakan ulang dengan nilai baru.
4. Login sebagai `user` lalu panggil `POST /wallet/topup` dengan body seperti `{"amount":"50000"}` (rupiah utuh, Rp10.000 sampai Rp10.000.000, tanpa `Idempotency-Key`). Response-nya top-up `pending` dengan `redirect_url`; saldo belum berubah. Halaman **Top-up** di frontend melakukan hal yang sama dan langsung membuka `redirect_url`.
5. Buka `redirect_url`, pilih metode seperti BCA Virtual Account, lalu bayar di [simulator Midtrans Sandbox](https://simulator.sandbox.midtrans.com).
6. Midtrans mengirim notifikasi ke `POST /api/v1/webhooks/midtrans`. `GET /wallet/topups/{topup_id}` kini melaporkan `paid` beserta `paid_at`, `GET /wallet` menunjukkan saldo baru, dan `GET /wallet/transactions` menampilkan entri `topup`. Notifikasi yang terulang tidak pernah menambah saldo dua kali. Setelah selesai di Snap, browser kembali ke halaman **Status Top-up** di frontend (`/user/topups/finish`, dari `MIDTRANS_FINISH_URL`), yang memeriksa status setiap 3 detik selama maksimal 2 menit lalu menampilkan hasilnya.

Link pembayaran berlaku 60 menit; pembayaran yang kedaluwarsa atau dibatalkan menandai top-up `expired` atau `failed` tanpa menyentuh saldo. Tanpa `MIDTRANS_SERVER_KEY`, kedua route Midtrans menjawab 404 dan top-up simulasi di atas tetap tersedia.

## Development Tanpa Docker untuk API

Hanya PostgreSQL dan Redis yang jalan di Docker, sedangkan API lewat `go run`, jadi perubahan kode langsung terpakai saat restart tanpa build ulang image.

```bash
cp .env.example .env                 # sekali, dari root repo
docker compose up -d postgres redis

cd backend
make migrate-up                      # butuh CLI migrate
set -a; source ../.env; set +a       # muat .env ke shell
go run ./cmd/api/main.go
```

Pakai salah satu: cara ini atau container `api`, jangan keduanya, karena port-nya sama. Jalankan `docker compose stop api` dulu bila container itu menyala.

## Membuat Akun Admin

Tidak ada endpoint register publik untuk admin: akun admin dibuat oleh orang yang punya akses ke server dan database. Password dibaca dari standard input, jadi tidak pernah muncul di riwayat shell maupun daftar proses, dan aturannya sama dengan register biasa.

Lokal (dari `backend/`, dengan `.env` sudah dimuat seperti di atas):

```bash
read -rs ADMIN_PASSWORD              # ketik password; tidak tampil di layar
printf '%s\n' "$ADMIN_PASSWORD" | go run ./cmd/admin -email admin@paywaysim.id
unset ADMIN_PASSWORD
```

Dengan stack Docker, image membawa perintah yang sama sebagai `/admin` (dari root repo):

```bash
read -rs ADMIN_PASSWORD
printf '%s\n' "$ADMIN_PASSWORD" | docker compose exec -T api /admin -email admin@paywaysim.id
unset ADMIN_PASSWORD
```

Perintah ini hanya butuh `DATABASE_URL`. Setelah itu login lewat halaman login frontend (atau `POST /api/v1/auth/login`); access token-nya membawa role `admin`. Panel admin (`/admin`) menampilkan semua akun dengan filter role dan pencarian email, serta menonaktifkan atau mengaktifkan kembali akun user dan merchant (menonaktifkan juga mencabut semua sesinya); akun admin tidak bisa diubah dari panel. **Transaksi** (`/admin/transactions`) menampilkan seluruh ledger, dengan filter jenis, pemilik (klik email, atau **Lihat transaksi** di sebuah akun), dan rentang tanggal WIB. **Webhook** (`/admin/webhooks`) adalah log pengiriman ke semua merchant (status, jumlah percobaan, status HTTP dan error terakhir), dengan filter status atau merchant, serta tombol **Kirim ulang** untuk event yang gagal setelah semua percobaan.

## Log

API menulis satu baris log terstruktur per request (zap; JSON bila `APP_ENV=production`, teks mudah dibaca di development) berisi `request_id` (juga dikembalikan di header `X-Request-ID`), `method`, `route` (pola route, mis. `/api/v1/payments/:id`), `path` (tanpa query string), `status`, `latency`, `client_ip`, dan setelah login `user_id` (ditambah `merchant_id` untuk panggilan API key). Semua baris log lain dari request itu membawa `request_id` yang sama, dan `user_id` setelah login diperiksa. Level mengikuti hasil: `info` untuk 2xx/3xx, `warn` untuk 4xx, `error` untuk 5xx. Request yang ditinggal client (tab ditutup, koneksi putus) dicatat `info` dengan `client_canceled: true`, jadi baris `error` hanya berisi masalah server sungguhan. Peringatan client Redis lewat logger yang sama (`component: go-redis`). Di production, saring dengan `jq`, mis. `docker compose logs --no-log-prefix api | jq 'select(.level=="error")'` atau `jq 'select(.user_id=="<id>")'`.

## Perintah Umum

Backend (dari `backend/`):

| Perintah | Fungsi |
|---|---|
| `make test` | Unit test dengan race detector, sama dengan CI |
| `make test-integration` | Unit test ditambah integration test ke PostgreSQL asli yang dinyalakan testcontainers-go (Docker harus menyala), sama dengan CI |
| `make lint` | golangci-lint, sama dengan CI |
| `make docs` | Generate ulang dokumentasi API (OpenAPI 2.0) di `internal/apidocs` dari anotasi swag; CI gagal bila belum diperbarui |
| `make migrate-up` | Pasang semua migration yang belum jalan (`n=2` untuk dua saja) |
| `make migrate-down` | Mundur satu migration (`n=2` untuk dua) |
| `make migrate-version` | Tampilkan versi skema saat ini |
| `make migrate-create name=create_xxx` | Buat pasangan file migration baru |

Load dan concurrency test: `go test -race -tags=integration -count=1 -run TestLoad_ -v ./internal/handler/http/` mengirim sampai 158 request uang sekaligus (transfer, refund, dan burst yang kena rate limit) lewat router lengkap dengan rate limiter, idempotency, PostgreSQL, dan Redis asli, lalu membuktikan tidak ada uang yang tercipta atau hilang. Metode, hasil, dan uji mutasi: [docs/load-test.md](docs/load-test.md).

Frontend (dari `frontend/`):

| Perintah | Fungsi |
|---|---|
| `npm run dev` | Dev server di `localhost:5173` |
| `npm run build` | Typecheck dan build production ke `dist/` |
| `npm run lint` | oxlint, warning ikut menggagalkan |
| `npm run format` | Format dengan Prettier |

## Konfigurasi

API membaca konfigurasi dari environment variable dan menolak start bila ada yang kosong atau dependency tidak terjangkau. Nilai untuk lokal ada di [.env.example](.env.example):

| Variable | Keterangan |
|---|---|
| `APP_ENV` | `development` (log mudah dibaca, level debug) atau `production` (log JSON) |
| `PORT` | Port HTTP API |
| `DATABASE_URL` | Connection string PostgreSQL |
| `REDIS_URL` | Connection string Redis |
| `WEBHOOK_SECRET_ENCRYPTION_KEY` | Kunci AES-256 (base64 dari 32 byte) untuk mengenkripsi webhook secret merchant. Buat kunci baru untuk production dengan `openssl rand -base64 32` |
| `JWT_SECRET` | Kunci HMAC (base64 dari 32 byte) untuk menandatangani access token login. Wajib beda dari `WEBHOOK_SECRET_ENCRYPTION_KEY`; buat kunci baru untuk production dengan cara yang sama |
| `TRUSTED_PROXIES` | Opsional. IP atau CIDR reverse proxy (mis. Caddy), dipisah koma, yang boleh mengirim IP klien asli lewat `X-Forwarded-For`. Kosong berarti tidak ada: IP klien diambil dari koneksi, jadi tidak bisa dipalsukan lewat header. `/0` ditolak |
| `ENABLE_API_DOCS` | Opsional, `true` atau `false` (bawaan). Menyajikan Swagger UI di `/api/docs/`. Menyala di `.env.example` dan compose untuk kerja lokal; matikan di production kecuali dokumentasi memang ingin terbuka untuk umum |
| `ENABLE_SIMULATED_TOPUP` | Opsional, `true` atau `false` (bawaan). Memasang `POST /wallet/topup/simulated`, yang menambah saldo wallet pemanggil tanpa pembayaran (rupiah utuh, Rp10.000 sampai Rp10.000.000, 10 per menit per user). Jalur cadangan demo bila Midtrans Sandbox tidak bisa diakses; bila mati, route tidak ada (404), dan `GET /config` (publik) melaporkannya sebagai `simulated_topup`. Menyala di `.env.example` dan compose untuk kerja lokal |
| `PUBLIC_APP_URL` | Opsional. Origin frontend tanpa path, mis. `https://paywaysim.example`, untuk menyusun `checkout_url` setiap invoice (`<PUBLIC_APP_URL>/pay/<payment_id>`). Kosong berarti `checkout_url` bernilai null. `http://localhost:5173` (Vite) di `.env.example` dan compose |
| `MIDTRANS_SERVER_KEY` | Server key Midtrans (Dashboard → Settings → Access Keys; key sandbox berawalan `SB-Mid-`). Rahasia: dipakai untuk Basic Auth Snap API dan signature webhook. Opsional di development: kosong berarti top-up Midtrans mati, jadi stack tetap jalan tanpa akun Midtrans (`GET /config` melaporkannya sebagai `midtrans_topup`). Wajib bila `APP_ENV=production` |
| `MIDTRANS_ENV` | `sandbox` (bawaan) atau `production`. Terpisah dari `APP_ENV`: PayWaySim yang sudah di-deploy tetap memakai sandbox, jadi tidak ada uang asli yang berpindah. Key sandbox dengan `production` ditolak saat startup |
| `MIDTRANS_NOTIFICATION_URL` | Opsional. URL `https://` lengkap yang dihubungi Midtrans setelah pembayaran, dikirim per transaksi (`X-Override-Notification`); path-nya `/api/v1/webhooks/midtrans`. Untuk kerja lokal, pakai tunnel seperti ngrok. Kosong berarti memakai Notification URL di dashboard Midtrans |
| `MIDTRANS_FINISH_URL` | Opsional. Halaman frontend `http://` atau `https://` lengkap, tujuan browser setelah selesai di Snap. Kosong berarti memakai Finish URL di dashboard Midtrans |
| `MIDTRANS_TIMEOUT` | Opsional, bawaan `8s`. Batas waktu satu panggilan ke API Midtrans, lebih dari 0 dan maksimal `15s` |
| `PAYMENT_EXPIRY_INTERVAL` | Opsional, bawaan `1m`. Seberapa sering scanner latar belakang menandai invoice pending yang lewat batas bayar menjadi `expired`, dari `1s` sampai `1h`. Checkout memeriksa batas bayar sendiri, jadi nilai ini hanya menentukan seberapa cepat daftar invoice menampilkan `expired` |
| `PAYMENT_EXPIRY_BATCH_SIZE` | Opsional, bawaan `500`. Jumlah invoice paling banyak yang ditandai dalam satu update database, dari `1` sampai `10000`; scanner mengulang batch sampai habis |
| `WEBHOOK_ALLOW_PRIVATE_TARGETS` | Opsional, `true` atau `false` (bawaan). Perlindungan SSRF untuk webhook ke merchant: saat mati, `callback_url` yang mengarah ke `localhost` atau IP privat, loopback, maupun link-local (mis. `169.254.169.254`) ditolak dengan 400. `true` mengizinkan tujuan seperti itu untuk penerima webhook di komputer sendiri; menyala di `.env.example` dan compose, dan server menolak start bila `true` dengan `APP_ENV=production` |
| `WEBHOOK_TIMEOUT` | Opsional, bawaan `10s`. Batas waktu satu percobaan webhook ke merchant (koneksi sampai body response), dari `1s` sampai `30s`. Merchant yang lebih lambat dicatat gagal lalu dicoba lagi. Event yang sedang diklaim tersembunyi dari worker lain selama nilai ini ditambah 15 detik |
| `WEBHOOK_WORKERS` | Opsional, bawaan `5`. Jumlah webhook yang dikirim bersamaan, sekaligus jumlah event per putaran, dari `1` sampai `50` |
| `WEBHOOK_POLL_INTERVAL` | Opsional, bawaan `5s`. Seberapa sering worker webhook mencari event yang jatuh tempo, dari `1s` sampai `1m`. Pembayaran yang berhasil langsung membangunkan worker, jadi nilai ini terutama mengatur retry |
| `WEBHOOK_MAX_ATTEMPTS` | Opsional, bawaan `5`. Jumlah percobaan kirim sebelum webhook menyerah menjadi `failed`, dari `1` sampai `20` |
| `WEBHOOK_RETRY_BASE` | Opsional, bawaan `30s`. Jeda setelah percobaan pertama gagal, dari `1s` sampai `1h`; berlipat dua setiap kegagalan dan digeser acak paling jauh ±20% (bawaan: sekitar 30 dtk, 1 mnt, 2 mnt, 4 mnt). Isi `2s` untuk demo retry yang cepat |

## Troubleshooting

- **`bind: address already in use` di port 8080:** container `api` dan `go run` menyala bersamaan. Matikan salah satunya.
- **API masih memakai nilai lama setelah `.env` diubah:** shell menyimpan variable yang dimuat sebelumnya. Jalankan lagi `set -a; source ../.env; set +a`.
- **`WEBHOOK_SECRET_ENCRYPTION_KEY is required` atau `JWT_SECRET is required` saat start:** `.env` disalin sebelum variable ini ada. Salin barisnya dari `.env.example`, lalu muat ulang `.env`.
- **`/ready` mengembalikan 503:** PostgreSQL atau Redis mati. Response sengaja tidak menyebut yang mana; namanya ada di log API (`docker compose logs api` bila jalan di Docker). Nyalakan dengan `docker compose up -d postgres redis`.
