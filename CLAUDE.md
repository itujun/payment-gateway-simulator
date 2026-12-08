# PayWaySim — Panduan Konteks Claude Code

Simulasi Payment Gateway & E-Wallet (Go 1.27.x, Gin, PostgreSQL 18, Redis, Midtrans Sandbox).
Satu binary menjalankan HTTP API server dan goroutine worker pool secara bersamaan.
Monorepo: `backend/` (Go) dan `frontend/` (React). Semua path Go di dokumen ini relatif terhadap `backend/`.

## Alur Kerja Belajar

- Claude berperan sebagai **Lev**, senior engineer sekaligus mentor Juna (junior).
- Lev menulis kode hanya di folder ini. Juna mengetik ulang ke folder `payment-gateway-simulator`; folder itu tidak boleh disentuh.
- Satu task per putaran, satu commit lokal per task (folder ini tidak di-push). Repo Juna yang di-push ke GitHub.
- Satu sesi Claude Code per task. Awal sesi: baca `docs/progress.md`, jalankan pengecekan di bagian Sinkronisasi, lalu lanjutkan task **Berikutnya**. Akhir task: perbarui Status di `docs/progress.md`, tambahkan baris Riwayat Sesi (dan catatan Pemahaman Juna) di `docs/progress-archive.md`, lalu commit. Jaga `progress.md` di bawah ±150 ribu karakter: catatan per task masuk arsip, bukan `progress.md`.
- Dokumen tidak diketik ulang: setelah commit, Juna menyalin `docs/` dan `CLAUDE.md` ke repo-nya dengan `cp`.
- `README.md` (Inggris) dan `README.id.md` (Indonesia) selalu diperbarui bersamaan, dengan isi yang sama. Keduanya diketik ulang oleh Juna.

## Referensi Dokumen (Baca Hanya Saat Dibutuhkan)

- **Progres & keputusan antar sesi** (dimuat otomatis): @docs/progress.md — perbarui status task, keputusan + alasan, dan isu terbuka di commit yang sama dengan task yang diselesaikan.
- Arsip progres (tidak dimuat otomatis; riwayat sesi, pemahaman Juna, catatan cek lama, keputusan per task): `docs/progress-archive.md` — baca bagian yang dibutuhkan saja.
- PRD & Aturan Bisnis: `@docs/prd-paywaysim.md`
- Urutan Task (Fase 0-4): `@docs/tasks-paywaysim.md`
- Skema DB, DDL & Locking: `@docs/database-design-paywaysim.md`
- Arsitektur & Alur Sistem: `@docs/architecture-paywaysim.md`
- Catatan belajar sqlc (jenis query, `$1` vs `@nama`/`sqlc.arg`/`sqlc.narg`, cast, tipe Go): `@docs/catatan-sqlc.md`

## Perintah Utama (Commands)

- Jalankan infra lokal (dari root): `docker compose up -d postgres redis`
- Jalankan semua service di Docker (dari root): `docker compose up -d --build` (migrate jalan dulu, lalu api di `127.0.0.1:8080`; jangan bersamaan dengan `go run`)
- Migration (dari `backend/`, butuh CLI `migrate`): `make migrate-up` (semua, atau `n=2`), `make migrate-down` (satu langkah, atau `n=2`), `make migrate-version`, `make migrate-create name=create_xxx`
- Generate kode sqlc (dari `backend/`): `sqlc generate` (sqlc v1.31.1; hasil di `internal/repository/postgres/sqlcgen`, di-commit, jangan diedit manual; CI `lint` menjalankan `sqlc diff`)
- Siapkan env lokal (sekali, dari root): `cp .env.example .env`
- Jalankan server dev (dari `backend/`): `set -a; source ../.env; set +a; go run ./cmd/api/main.go`
- Buat akun admin (dari `backend/`, `.env` sudah dimuat; tidak ada route register admin): `printf '%s\n' "$ADMIN_PASSWORD" | go run ./cmd/admin -email admin@paywaysim.id` (password dari stdin, hanya butuh `DATABASE_URL`; di container: `docker compose exec -T api /admin -email ...`)
- Jalankan unit test (dari `backend/`): `go test -v -race ./...`
- Integration test (dari `backend/`, Docker harus menyala): `make test-integration` (build tag `integration`, file `*_integration_test.go`; testcontainers-go menyalakan `postgres:18-alpine` sendiri, satu container per package, satu database salinan template per test lewat `testdb.New(t)`; package baru wajib punya `TestMain` yang memanggil `testdb.Run`; Redis asli lewat `testredis.Client(t)` + `testredis.Run`, satu container bersama per package, jadi key tiap test wajib unik; package yang memakai keduanya memanggil `m.Run()` sendiri lalu `testredis.Cleanup()` + `testdb.Cleanup()`, seperti `handler/http`)
- Lint (dari `backend/`): `make lint` (golangci-lint v2.15.0, sama dengan CI; pasang: `GOTOOLCHAIN=go1.27.3 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0`). `make test` = test yang dijalankan CI
- CI (`.github/workflows/ci.yml`): `lint` (+ `sqlc diff`) ∥ `test` ∥ `integration` (`make test-integration`) ∥ `migrations` (up → down semua → up di PostgreSQL 18) → `build` image; `frontend` (`npm ci`, lint, format:check, test, build) jalan sendiri secara paralel. Naikkan versi golangci-lint di workflow dan perintah pasang di atas bersamaan
- Frontend (dari `frontend/`, npm): `npm install` (sekali), `npm run dev` (Vite di `localhost:5173`, `/api` di-proxy ke `localhost:8080`), `npm run build` (typecheck `tsc -b` + build ke `dist/`), `npm run lint` (oxlint, warning = gagal), `npm test` (Vitest, file `*.test.ts` di `src/`; `fetch` palsu lewat `src/test/fake-api.ts`), `npm run format` / `npm run format:check` (Prettier + urutan class Tailwind). Komponen shadcn: `npx shadcn@latest add <nama>` lalu `npm run format` (masuk ke `src/components/ui/`, jangan diketik ulang manual)
- Frontend memanggil backend hanya lewat `src/lib/api-client.ts` (`api<T>("/path")`, prefix `/api/v1` otomatis, `auth: false` untuk login/register/logout). Access token hanya di memori (`src/lib/session.ts`), tidak pernah di localStorage; refresh hanya lewat `refreshSession` (satu per satu, Web Locks); logout lewat `logOut` (kunci yang sama). Route di `src/routes.tsx` (React Router v8, `createBrowserRouter`, `RouterProvider` dari `react-router/dom`; di test `createMemoryRouter` + `RouterProvider` dari `react-router`); halaman per role di bawah `RequireRole` (`src/routes/guards.tsx`), menu per role di `navItems` (`src/components/app-shell.tsx`). Guard frontend hanya UX; hak akses tetap di backend. Halaman di-lazy-load lewat `page(...)` di `routes.tsx` (named export). Data server lewat TanStack Query: `queryOptions` di `src/lib/*-api.ts`, cache dibuang saat sesi berakhir/berganti user (`bindSessionToCache`), mutasi tidak pernah di-retry otomatis; setelah mutasi saldo `invalidateQueries({ queryKey: walletKeys.all })`, saldo tidak dihitung di browser. Uang dari API (string) diformat lewat `formatIDR` (`src/lib/money.ts`), jangan `parseFloat`. Waktu ditampilkan dan difilter dalam WIB lewat `src/lib/datetime.ts` (zona tetap, bukan zona browser). Mutasi uang ber-Idempotency-Key memakai `useIdempotencyKey` (`src/hooks/use-idempotency-key.ts`: key sama selama isi sama, `reset()` setelah sukses, `settle(err)` setelah gagal; key dibuang hanya bila hasilnya pasti), header `Idempotent-Replayed` dibaca lewat `apiWithHeaders`; pindah ke halaman luar (Midtrans) hanya lewat `redirectTo` (`src/lib/browser.ts`, HTTPS saja). Daftar ber-cursor memakai `infiniteQueryOptions` + `InfiniteList` (`src/components/infinite-list.tsx`), filternya di query string lewat `useUrlFilters`. Test komponen: `// @vitest-environment jsdom` di baris pertama file, app dibuka lewat `renderApp(path)` (`src/test/render-app.tsx`; QueryClient baru per test tanpa retry)
- Generate Swagger/OpenAPI (dari `backend/`): `make docs` (swag v1.16.6 lewat `go tool`, versi dikunci baris `tool` di `go.mod`; `swag fmt` merapikan anotasi lalu `swag init` menulis `internal/apidocs`, di-commit, jangan diedit manual; info umum API di `internal/handler/http/doc.go`; CI `lint` gagal bila `make docs` mengubah file. Swagger UI di `/api/docs/` bila `ENABLE_API_DOCS=true`)

## Aturan Clean Architecture (WAJIB)

Arah dependency selalu ke dalam: `handler/http` -> `usecase` -> `domain` <- `repository (postgres/redis)`.

- `internal/domain/`: Hanya berisi struct entitas dan interface repository. DILARANG mengimpor package luar, library HTTP/Gin, atau sqlc — satu-satunya pengecualian `github.com/google/uuid`. Uang memakai `domain.Money` (int64 sen), konversi ke `NUMERIC` di repository.
- `internal/usecase/`: Berisi logika bisnis (`auth/`, `wallet/`, `payment/`, `refund/`, `webhook/`). Hanya bergantung pada interface di `domain`.
- `internal/repository/postgres/`: Implementasi interface domain menggunakan kode hasil generate `sqlc` (`db/queries/*.sql`). DILARANG menggunakan ORM (GORM).
- `internal/worker/`: Goroutine pool pengiriman webhook, retry scanner, dan invoice-expiry scanner. Wajib terikat pada `context` utama untuk graceful shutdown.

## Pantangan & Aturan Kritis Database / Finansial

1. **Tipe Data:** Gunakan `uuidv7()` bawaan PG18 untuk PK, `NUMERIC(19,2)` untuk uang (JANGAN PERNAH gunakan float/double), `TIMESTAMPTZ` untuk waktu, dan `TEXT` + `CHECK` constraint untuk status/role (bukan Postgres ENUM).
2. **Pessimistic Locking & Anti-Deadlock:** Semua mutasi saldo (top-up, transfer, payment, refund) WAJIB di dalam satu DB transaction menggunakan `SELECT ... FOR NO KEY UPDATE`.
3. **Urutan Lock Transfer P2P:** Saat mengunci 2 wallet pada transfer P2P, WAJIB mengunci wallet dengan UUID lebih kecil terlebih dahulu (`$id_lebih_kecil` lalu `$id_lebih_besar`) terlepas dari siapa pengirim/penerima untuk mencegah deadlock. Antar tabel: jalur invoice (checkout, refund) `payment_requests → wallets → merchants`; top-up `topups → wallets`; auth `users → refresh_tokens`. Semua lock baris `FOR NO KEY UPDATE`, kunci induk sebelum INSERT anak ber-FK (database-design Bagian 5).
4. **Immutable Ledger:** Setiap perubahan saldo wajib menyisipkan baris baru di tabel `transactions` beserta snapshot `balance_after` dan mematuhi constraint `chk_exactly_one_owner` (`wallet_id` XOR `merchant_id`).
5. **Relasi User 1:1:** `users` dengan `role='user'` berpasangan 1:1 dengan `wallets`; `role='merchant'` berpasangan 1:1 dengan `merchants` (autentikasi dashboard via JWT, autentikasi Payment API via API Key yang di-hash).
6. **Idempotency-Key (Redis):** Header wajib di endpoint mutasi uang (kosong → 400). Key `idempotency:{user_id}:{endpoint}:{idempotency_key}` (hash Redis, skrip Lua atomik setara `SET NX`; TTL `processing` ±60 dtk, `completed` 24 jam), simpan SHA-256 path param (nilai parameter route, bukan path lengkap, supaya dua pintu satu endpoint saling replay) + body kanonik: hash beda → `422 IDEMPOTENCY_KEY_REUSED`, `processing` → `409 IDEMPOTENCY_IN_PROGRESS`, `completed` → response tersimpan tanpa proses ulang (header `Idempotent-Replayed: true`). Hanya hasil deterministik (2xx, 422) yang disimpan, selain itu catatan dilepas. Header kosong → `400 IDEMPOTENCY_KEY_REQUIRED`, format salah → `400 INVALID_IDEMPOTENCY_KEY`; Redis gagal → `503` + `Retry-After` (fail closed, beda dengan rate limit). Dipasang lewat `middleware.Idempotency(store, endpoint, subject)` (nama endpoint dicatat di kolom `idempotency` `routePolicy`; `TestRoutePolicy_IdempotencyEnforced` memastikan dipasang setelah `Auth` dan rate limit); handler mengambil `reference_id` dari `middleware.ReferenceIDFrom(c)`. `reference_id = UUIDv5(user_id+endpoint+key)` dicek di dalam tx sebagai backstop, ditegakkan oleh `UNIQUE (reference_id, type)`. Detail: database-design Bagian 6.
7. **Keamanan & Midtrans:** Hash password dengan Argon2id. Verifikasi signature webhook Midtrans (SHA-512, konfirmasi ke dokumentasi resmi di T1.12) sebelum menambah saldo (dilarang optimistic update dari client). Payload webhook keluar ke merchant wajib ditandatangani HMAC-SHA256 dengan secret per merchant (terenkripsi di DB). API key: tampil sekali saat dibuat, lalu hanya prefix; tersedia rotate.
8. **Outbox Webhook:** Baris `webhook_logs` wajib ditulis di DB transaction yang sama dengan perubahan status payment/refund. Worker mengambil job dari tabel (`FOR UPDATE SKIP LOCKED`), bukan dari channel in-memory yang diisi setelah `COMMIT`. Pengiriman bersifat at-least-once.
9. **SSRF:** `callback_url` wajib HTTPS di production, dan HTTP client webhook wajib menolak IP privat/loopback/link-local saat koneksi dibuat (bukan hanya saat validasi input).
10. **Top-up Simulasi:** Hanya aktif bila `ENABLE_SIMULATED_TOPUP=true`, dengan batas nominal dan rate limit.

## Konvensi Error Response & Config

- Semua route API memakai prefix `/api/v1`.
- Semua error HTTP wajib menggunakan format JSON tunggal:
  `{ "error": { "code": "KODE_ERROR", "message": "Pesan deskriptif" } }`
- Kode status: `400` (input tidak valid), `401` (token salah/kedaluwarsa), `403` (RBAC), `404` (tidak ditemukan), `409` (konflik state: duplikat resource atau Idempotency-Key sedang diproses — dibedakan lewat `error.code`, mis. `EMAIL_ALREADY_EXISTS` vs `IDEMPOTENCY_IN_PROGRESS`), `422` (aturan bisnis gagal, mis. `INSUFFICIENT_BALANCE`), `429` (`RATE_LIMITED` + header `Retry-After` detik — jatah rate limit habis), `500` (internal error), `502` (`PAYMENT_GATEWAY_ERROR` — gateway hulu gagal), `503` (+ `Retry-After`; server sibuk / Redis idempotency mati).
- **Rate limit (WAJIB untuk setiap route baru, berlaku sejak T4.2 selesai):** isi kolom `limits` di `routePolicy` (`rbac_test.go`) — `limited(nama...)` atau `exemptLimit("alasan")`; test gagal bila kosong. Urutan chain: `Auth` → `RequireRole` → rate limit → `Idempotency` → handler. Subjek: IP (`ByClientIP`, IP klien hanya dari `TRUSTED_PROXIES`), user (`ByUser`), atau email login.
- **Dokumentasi API (WAJIB untuk setiap route baru, berlaku sejak T4.5 selesai):** anotasi swag di handler (`@Router`, `@Security BearerAuth` bila `routePolicy` punya `roles` tanpa `apiKey`, `@Security APIKeyAuth` bila `apiKey: true`, `@Param Idempotency-Key` (header, wajib) + `@Failure` 400 `IDEMPOTENCY_KEY_REQUIRED`/`INVALID_IDEMPOTENCY_KEY`, 409 `IDEMPOTENCY_IN_PROGRESS` + `Retry-After`, 422 `IDEMPOTENCY_KEY_REUSED`, 503 `SERVICE_UNAVAILABLE` + `Retry-After` bila `routePolicy` punya `idempotency`, `@Failure 401 "UNAUTHORIZED"` untuk route ber-login, `@Failure 403 "FORBIDDEN"` bila hanya sebagian role, `@Failure 429 "RATE_LIMITED"` + `@Header 429 {integer} Retry-After` bila `limited(...)`; beberapa kode di satu status ditulis `"ACCOUNT_DISABLED or FORBIDDEN"`) lalu `make docs`; `TestAPIDocs_*` (`api_docs_contract_test.go`) gagal bila tidak cocok. Route di luar `/api/v1` (mis. `/api/docs`) tidak masuk spec. Dua pintu satu handler (API key & JWT) = method tipis terpisah (`CreateFromDashboard`) agar tiap pintu punya `@Security` sendiri.
- Seluruh environment variable dimuat & divalidasi saat startup di `internal/config` (fail fast). Jangan pernah membaca `os.Getenv` di luar `internal/config` dan jangan pernah commit file `.env`.

## Aturan Efisiensi Token (Instruksi Respons Claude)

- Jawab langsung ke inti teknis tanpa basa-basi pembuka/penutup.
- Saat memodifikasi kode, berikan perubahan secara terarah (fokus pada fungsi/blok yang diubah).
- Jangan mengubah file hasil generate `sqlc` secara manual; ubah file `.sql` di `db/queries/` lalu jalankan `sqlc generate`.
- Penjelasannya bisa dibuat lebih mudah dipahami sebagai pembelajaran atau dalam bentuk analogi jika sekiranya lebih mudah dipahami, namun tetap harus ringkas, jelas, padat, to the point, dan tidak bertele-tele.
- Gunakan best practice penulisan kode yang modular, type-safe, don't repeat your self, dan efisien.
- Jika instruksi kurang jelas atau ada asumsi arsitektur yang krusial, tanyakan dahulu sebelum menulis kode panjang.
- Terapkan dan tonjolkan fitur-fitur essensial pada kedua bagian, yaitu bagian backend dan frontend.
