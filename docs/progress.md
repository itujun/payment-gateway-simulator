# Progres PayWaySim

Catatan antar sesi. Perbarui di commit yang sama dengan task yang diselesaikan.

## Status

- **Selesai:** Fase 0 (T0.1 sampai T0.11) di folder Claude dan repo Juna; CI hijau (lima job) setelah push T0.11. T1.1 selesai di kedua folder (DB lokal Juna di versi 5); CI hijau (lima job) setelah push T1.1
- **Berikutnya:** T1.2 (register user & merchant dengan Argon2id)
- **Repo Juna:** `git@github.com:itujun/payment-gateway-simulator.git`, branch `main`, sudah di-push lewat SSH
- **Lingkungan:** Node v24.18.0 + npm 11.16.0 (nvm); Docker terpasang (daemon perlu dinyalakan dulu bila mati); CLI `migrate` v4.19.1 terpasang; `golangci-lint` v2.15.0 terpasang di `~/go/bin` (dibangun dengan go1.27.3); `swag` dipasang saat dibutuhkan

## Sinkronisasi

Juna boleh mengubah kode saat mengetik ulang, jadi repo Juna adalah acuan untuk kode yang sudah diketik.

- **Awal sesi:** jalankan `diff -r -x .git -x .env -x node_modules -x dist payment-gateway-simulator-claude payment-gateway-simulator` dari folder induk (hanya membaca). Perbedaan `frontend/package-lock.json` wajar bila npm me-resolve versi patch berbeda; cukup pastikan `package.json` sama. Laporkan perbedaannya dan samakan folder Claude sebelum task baru. Salah ketik jangan ikut disalin; beri tahu Juna.
- **Akhir task:** perbarui file ini, commit di folder Claude, lalu ingatkan Juna menyalin `docs/` dan `CLAUDE.md`, commit, dan push.
- **Terakhir dicek (akhir T1.1):** seluruh repo sama persis.
- **Compose:** `name` dan `container_name` sama di kedua folder, jadi keduanya memakai container dan volume yang sama. Jangan jalankan `docker compose down -v` dari folder Claude tanpa izin Juna. Untuk uji stack lengkap, pakai project terpisah (`-p paywaysim-t07`) dengan file override di scratchpad yang me-reset `container_name` (`!reset null`) dan mengganti port (`!override`), lalu `down -v` project itu saja. Uji migration di database sementara, lalu hapus; `migrate version` pun membuat tabel `schema_migrations`, jadi jangan arahkan ke DB `paywaysim` milik Juna.

## Pemahaman Juna

- **T0.3:** sudah membahas port, timeout server, pemisahan `main`/`run`/`serve`, sinyal, context, channel, goroutine, `select`, `httptest`, dan `-race`. Juna suka penjelasan singkat dengan analogi.
- **T0.4:** sudah membahas `Ping` pada pool lazy, kebocoran password di error, `ReadinessCheck` sebagai fungsi, dan env terminal yang basi setelah `.env` berubah (`source` ulang).
- **T0.5:** sudah membahas `include` dan `.PHONY` di Makefile, tipe `UUID`, jenis UUID v4/v7/v8, `CHECK` dan jebakan `NULL`, `TEXT` vs `VARCHAR` (255 kebiasaan MySQL), `TIMESTAMPTZ` (simpan momen UTC, zona hanya tampilan), `NUMERIC(19,2)` serta pembulatannya, dan waktu `CHECK` diperiksa.
- **T0.6:** sudah membahas perbedaan config zap, sampling, stacktrace, `RFC3339Nano`, context dan `contextKey`, `zap.NewNop`, middleware dua lapis fungsi, regex request ID, urutan middleware, `fmt.Printf` dengan `go test -v`, `go vet`, `set -a`, dan dasar `curl`. Juna suka penjelasan per baris. Saat mengetik ulang sering ada salah ketik kecil dan bagian terlewat, jadi selalu cek `diff` per langkah; test yang lolos belum tentu berarti file sudah lengkap.
- **T0.7:** sudah membahas multi-stage build, cache layer `go mod download`, `--mount=type=cache`, `CGO_ENABLED=0`, distroless nonroot, exec form `ENTRYPOINT` dan PID 1, anchor YAML, `depends_on` dengan `condition`, `stop_grace_period`, `docker compose config --quiet`, final newline, serta `--amend` hanya untuk commit yang belum di-push (sudah di-push → commit baru, jangan force push). Sebelum melaporkan push selesai, cek `git status -sb`.
- **T0.8:** sudah membahas `permissions` token CI, `concurrency`, job paralel dengan `needs`, service container, `--network host` (host `localhost`, bukan nama service compose), `github.event_name` vs `github.event.name` (yang kedua kosong tanpa error), `go mod tidy -diff`, `nolintlint`, pengecualian linter untuk `_test.go`, Dependabot, Conventional Commits, dan satu commit untuk satu hal. Dua bug T0.8 (host `postgres` dan `event.name`) lolos lint lokal dan YAML valid, jadi untuk workflow selalu cek `diff`, jangan hanya mengandalkan validator.
- **T0.9:** sudah membahas generator vs ketik ulang, alias `@/` (`paths` di tsconfig + `resolve.alias` di Vite), Tailwind v4 tanpa config JS, `dependencies` vs `devDependencies` (dan `npm audit --omit=dev`), Same-Origin Policy dan CORS, proxy Vite (urutan request, 502 saat backend mati, hanya hidup di `npm run dev`), serta Caddy sebagai padanannya di production.
- **T0.10:** sudah membahas kenapa oxlint dipilih (dukungan TypeScript 7), `--deny-warnings`, `overrides` per folder, `.nvmrc` sebagai satu sumber versi Node, `npm ci` vs `npm install`, dan resolusi `node_modules` ke folder induk (paket yang salah tempat tetap jalan di laptop tapi gagal di CI). Sebelum `npm install`, cek dulu folder aktif dengan `pwd`.
- **T1.1:** sudah membahas `Money` dalam sen (float tidak tepat), entitas domain tanpa tag JSON, migration baru alih-alih mengedit yang lama, interface ditulis saat pemakainya ada, `*string` untuk nilai opsional, dua lapis normalisasi email (aplikasi + `CHECK`), transaksi implisit multi-statement, dan pentingnya menguji file `down`. Salah ketik di file `down` tidak tertangkap test maupun `up`, jadi cek `diff` tetap wajib.

## Riwayat Sesi

| Task | Hasil | Catatan |
|---|---|---|
| T0.1 | Monorepo, `.gitignore`, dan dokumen selaras | Rekomendasi desain Lev disetujui Juna; lihat tabel Keputusan |
| T0.2 | Go module dan kerangka package di `backend/` | `go build`, `go vet`, dan `go test` lolos |
| T0.3 | Config, Gin router, `GET /api/v1/health`, graceful shutdown | Test lolos dengan `-race`; Juna mengetik ulang, mengganti respons health menjadi `{"status":"OK"}`, dan mengonfirmasi uji `curl`, `Ctrl+C`, serta fail fast |
| T0.4 | pgx pool, client Redis, `GET /api/v1/ready`, compose minimal, `.env.example` | Test lolos dengan `-race`; uji binary: `/ready` 503 saat Redis/PostgreSQL mati dan pulih sendiri, `/health` tetap 200, fail fast, SIGTERM exit 0; Juna mengonfirmasi test lolos dan `/ready` 200, mengganti kredensial compose menjadi `paywaysim`, menambah `name` serta `container_name`, dan menguji `/ready` 503 saat Redis mati serta server gagal start tanpa Redis |
| T0.5 | Migration `users`, `wallets`, `merchants` + `backend/Makefile` | Uji di database sementara: up, down bertahap, up ulang, parameter `n`, dan constraint (unique, check, FK) lolos; `id` terbukti UUIDv7; Juna mengetik ulang dan DB lokalnya di versi 3 |
| T0.6 | `internal/logger` (zap), middleware `RequestID` dan `RequestLogger`, semua `log` standar diganti kecuali dua kegagalan sebelum zap ada | Test lolos dengan `-race`; uji binary mode production dan development: ID valid dipakai ulang, ID tidak valid diganti, query string tidak masuk log, `/ready` 503 tercatat dengan `request_id` saat Redis sementara dimatikan, SIGTERM exit 0, fail fast exit 1 tanpa password di log. Panic hanya diuji lewat test, karena belum ada route yang bisa panic. Juna mengetik ulang; `go test -race` lolos dan uji `curl` di server asli sesuai harapan: ID valid dipakai ulang, ID tidak valid diganti, query string tidak masuk log, `Ctrl+C` berhenti bersih |
| T0.7 | `backend/Dockerfile` multi-stage (distroless nonroot), `backend/.dockerignore`, service `migrate` dan `api` di compose | Diuji di project compose terpisah: migrate memasang versi 3 lalu exit 0; `api` start setelah migrate selesai; `/health` dan `/ready` 200; image jalan sebagai UID 65532 (binary 19 MB); `docker stop` exit 0 kurang dari 1 detik; `up` ulang membuat migrate `no change`; Redis mati membuat api exit 1 (fail fast). Container dan volume Juna tidak tersentuh. Juna mengetik ulang (salah ketik `type=cached` membuat build gagal, sudah diperbaiki) dan melaporkan semua uji lolos: build, migrate `no change`, `/ready` 200, `stop` exit 0. Di-push sebagai `4e09093` + `fd406a6` (final newline) |
| T0.8 | `.github/workflows/ci.yml` (`lint` ∥ `test` ∥ `migrations` → `build`), `.github/dependabot.yml`, `backend/.golangci.yml`, target `make lint`/`make test` | Lokal: `golangci-lint config verify` lolos dan `make lint` 0 temuan tanpa mengubah file Go; `make test` lolos dengan `-race`; `go mod tidy -diff` bersih; YAML ketiga file valid; job `migrations` disimulasikan dengan perintah yang sama di container PostgreSQL 18 sementara (up 1-3, down semua, up 1-3, versi 3), lalu container dihapus. Juna mengetik ulang; dari cek `diff` Lev, Juna memperbaiki host `postgres` → `localhost` di `DATABASE_URL` job `migrations`, `github.event.name` → `github.event_name`, dan `nolintlint` kembali `true`. Di-push sebagai `2b8528f` (ci), `b88f4da` (style `.gitignore`), dan `8b322e5` (docs); keempat job hijau di tab Actions |
| T0.9 | `frontend/`: Vite 8 + React 19.3 + TypeScript 7 (template `react-ts`), Tailwind v4 lewat `@tailwindcss/vite`, shadcn/ui (`radix-nova`, Button), alias `@/`, proxy dev `/api`, halaman awal dengan tombol cek API | `npm run build` lolos (typecheck + build); `npm audit --omit=dev` 0 kerentanan; proxy dev diuji dengan stub di port 8080: `/api/v1/health` diteruskan utuh; Juna lalu menguji dengan Go API asli (`docker compose up -d --build` + `npm run dev`) dan tombol Cek API menampilkan "API aktif"; `oxlint` 1 peringatan di `button.tsx` hasil generate. Juna menjalankan generator dan mengetik ulang; Prettier di VS Code-nya mengubah gaya ke kutip ganda + titik koma (folder Claude ikut). Dari cek `diff` Lev, Juna memperbaiki komentar yang terbelah, import lewat alias `@/`, import `URL` di `vite.config.ts`, dan `package-lock.json` yang masih bernama `frontend`. Di-push sebagai `7ad18d3` (feat) dan `585a77c` (docs); keempat job backend hijau (job frontend belum ada, masuk T0.10) |
| T0.10 | oxlint (`--deny-warnings`, `only-export-components` dimatikan untuk `src/components/ui/**`), Prettier + `prettier-plugin-tailwindcss` (`.prettierrc.json`, `.prettierignore`), script `format`/`format:check`, `frontend/.nvmrc` (24), job CI `frontend`, Dependabot npm | Simulasi job CI lokal setelah `rm -rf node_modules`: `npm ci`, `lint` 0 temuan, `format:check` lolos, `build` lolos; `npm audit --omit=dev` 0 kerentanan; YAML valid; lint terbukti gagal (exit 1) pada hook bersyarat di file uji sementara. `npm run format` hanya mengubah gaya (titik koma, kutip, indent) di `button.tsx`, `index.css`, `utils.ts`, `main.tsx`, jadi file itu tidak diketik ulang. Juna mengetik ulang; dari cek `diff` Lev, Juna memperbaiki `npm install` yang jalan di root repo (Prettier hanya ketemu karena Node mencari `node_modules` ke folder induk, sehingga di CI akan gagal), salah ketik `npm cici` di `ci.yml`, final newline di `.nvmrc` dan `.prettierignore`, serta titik dua di komentar `backend/Makefile`. Di-push sebagai `f9b7d89` (build), `da86895` (style Makefile), dan `2724531` (docs); kelima job hijau, termasuk `frontend` |
| T0.11 | `README.md` (Inggris) + `README.id.md` (Indonesia): stack, struktur repo, prasyarat, mulai cepat lewat Docker, development dengan `go run`, perintah umum, konfigurasi, troubleshooting | Isi dicek terhadap kode: route `/health` dan `/ready`, isi `.env.example`, target Makefile, script npm, versi tool. Klaim awal Lev bahwa response 503 `/ready` menyebut dependency yang gagal ternyata salah (nama itu hanya masuk log) dan sudah dibetulkan sebelum commit. Perintah diambil dari langkah yang sudah diuji di T0.4 sampai T0.10, tidak dijalankan ulang di sesi ini. Bahasa dua versi dipilih Juna. Juna mengetik ulang; `diff` kosong sejak cek pertama. Di-push sebagai `a542f79`; kelima job hijau |
| T1.1 | `internal/domain`: `User`, `Role` (+ `Valid`), `NormalizeEmail`, `Merchant` (`CallbackURL *string`), `Money` (int64 sen); migration 000004 (`chk_users_email_lowercase`) dan 000005 (`callback_url` nullable + `chk_merchants_callback_url_not_empty`); DDL dan tabel di database-design diperbarui | `go test -race`, `go vet`, `make lint` (0 temuan) lolos. Uji migration di container PostgreSQL 18 sementara: email huruf besar ditolak, merchant tanpa callback diterima, `''` ditolak, `down 2` → `up` dengan data berisi `NULL`/`''` bolak-balik bersih, `down -all` → `up` ke versi 5, migration 4 gagal dengan rapi bila ada email huruf besar lalu pulih lewat `force`. Uji pertama menemukan dua bug di 000005 (up tidak mengembalikan `''` ke `NULL`; `BEGIN`/`COMMIT` manual membuat `migrate` gagal melepas advisory lock setelah error), sudah diperbaiki. Juna mengetik ulang dan menjalankan `make migrate-up` (versi 5, tidak dirty). Dari cek `diff` Lev, Juna memperbaiki `import "uuid"` (std Go 1.27, kemungkinan auto-import editor) → `github.com/google/uuid`, salah ketik `chk_merhcants_...` di file down 000005 (lolos test dan `up`, baru akan gagal saat `down` dan di job CI `migrations`), final newline di empat file SQL, dan tiga salah ketik komentar. Setelah perbaikan `diff` kosong, `go test -race` dan `make lint` lolos di repo Juna. Commit pertama Juna terpencet Enter dengan pesan `feat`; diperbaiki dengan `--amend` karena belum di-push. Di-push sebagai `fbc4cc0` (feat) dan `064778d` (docs); kelima job hijau, termasuk `migrations` (up → down semua → up melewati 000004 dan 000005) |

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
| `log` standar hanya untuk gagal `config.Load` dan `logger.New` | Format zap bergantung pada config, jadi zap belum ada di dua titik itu |
| Tanpa env `LOG_LEVEL` | Level mengikuti `APP_ENV`: debug di development, info di production; ditambah bila benar-benar dibutuhkan |
| Sampling dan stacktrace otomatis zap dimatikan | Sampling membuang log berulang, padahal log transaksi harus lengkap; stack otomatis hanya menunjuk ke middleware, jadi stack dicatat manual saat panic |
| `X-Request-ID` dari client dipakai bila cocok `^[A-Za-z0-9._-]{1,64}$`, selain itu dibuat UUID | Satu ID bisa ditelusuri lintas sistem tanpa membuka celah baris log palsu; ID hanya untuk penelusuran, tidak pernah untuk otorisasi |
| Log request hanya mencatat path, tanpa query string | Query string bisa memuat data sensitif |
| Writer recovery Gin `nil`, panic dicatat lewat zap | Log bawaan Gin mencetak header request dan hanya menyamarkan `Authorization` |
| `error` response tidak memuat request ID | Format error tunggal tetap; ID tersedia di header `X-Request-ID` |
| `/health` (proses hidup) dipisah dari `/ready` (PostgreSQL + Redis) | DB mati tidak membuat app dianggap rusak dan di-restart terus; disetujui Juna |
| `docker-compose.yml` minimal dibuat di T0.4 | T0.4 dan T0.5 butuh infra hidup; disetujui Juna, service app tetap di T0.7 |
| `DATABASE_URL` dan `REDIS_URL` wajib, gagal startup bila tidak terjangkau | Fail fast; ukuran pool diatur lewat `pool_max_conns` di `DATABASE_URL` bila perlu |
| `.env` dimuat lewat shell, tanpa godotenv | Tidak perlu dependency; aplikasi tetap membaca environment biasa |
| Error parse `REDIS_URL` tidak dibungkus | Error aslinya memuat password; dikunci oleh test |
| Nama proyek PayWaySim (kode `paywaysim`) | Nama PaySim sudah dipakai; path module dan nama repo tidak mengandung nama itu, jadi tetap |
| `redis:8-alpine` | Versi terbaru yang dipakai sejak T0.4; disetujui Juna |
| `SetTrustedProxies(nil)` sementara | Client tidak bisa memalsukan IP; diganti `TRUSTED_PROXIES` di T4.2 |
| `wallets` ikut di T0.5 | Sesuai urutan database-design Bagian 7, dan register user di T1.2 butuh wallet (1:1); disetujui Juna |
| Migration dijalankan lewat CLI `migrate` + Makefile | Tidak menambah dependency ke binary; `make` memakai `@` supaya `DATABASE_URL` (ada password) tidak tercetak |
| Waktu disimpan UTC, dikonversi ke WIB hanya di frontend | Satu acuan untuk log, DB, dan API; siap banyak zona; tidak bergantung setting server |
| `make migrate-down` default satu langkah, `n=N` untuk lebih | `down` tanpa angka berarti mundur sampai habis; default aman, jumlah lebih harus ditulis jelas. Diminta Juna |
| Image akhir `gcr.io/distroless/static-debian13:nonroot` | Tanpa shell dan package manager, jalan sebagai non-root; binary statis (`CGO_ENABLED=0`). Debug lewat log, bukan `docker exec sh`. Disetujui Juna |
| Migration lewat service `migrate` (`migrate/migrate:v4.19.1`) sekali jalan; `api` menunggu `service_completed_successfully` | Binary tetap tanpa dependency migrate, versi CLI sama dengan di host, dan pola yang sama dipakai di VPS (T4.6). Disetujui Juna |
| Healthcheck Docker untuk `api` ditunda ke T4.6 | Belum ada service yang menunggu `api` sehat; distroless tidak punya `wget`, jadi butuh subcommand di binary. Disetujui Juna |
| `api` di compose memakai `APP_ENV=development` dan `DATABASE_URL` lewat anchor YAML `x-database-url` | Compose ini untuk dev lokal; satu URL dipakai `migrate` dan `api` (DRY). Compose production dibuat terpisah di T4.6 |
| `stop_grace_period: 20s` | Lebih lama dari `shutdownTimeout` 15 detik; default `docker stop` hanya 10 detik lalu SIGKILL |
| CI: `lint`, `test`, `migrations` paralel, `build` menunggu ketiganya | Hasil lebih cepat keluar, dan semua error terlihat dalam satu push. Disetujui Juna |
| Action dipin ke tag mayor (`@v7`), versi baru lewat Dependabot (actions, gomod, docker; mingguan, dikelompokkan) | Mudah dibaca dan diketik ulang; semua action dari publisher terverifikasi. Pin SHA lebih tahan supply-chain attack, tapi 40 karakter rawan salah ketik. Disetujui Juna |
| Job `migrations`: up → down semua → up di PostgreSQL 18 (service container), lewat image `migrate/migrate:v4.19.1` | File down yang tidak lengkap ketahuan di PR; tanpa memasang CLI di runner, versi sama dengan compose. Disetujui Juna |
| golangci-lint v2.15.0, `default: standard` + bodyclose, errorlint, gosec, misspell, noctx, nolintlint, sqlclosecheck, unconvert; gosec dan noctx dikecualikan di `_test.go` | Linter dipilih yang relevan untuk HTTP client, SQL, dan keamanan; di test, kredensial palsu dan request `httptest` hanya memicu alarm palsu |
| goimports tanpa `local-prefixes` | Grup import internal terpisah hanya soal gaya, padahal mewajibkannya berarti mengubah 6 file yang sudah diketik |
| Build image di CI tanpa push, cache `type=gha` | Push ke ghcr.io beserta izin `packages: write` masuk di T4.7 |
| Scaffold frontend lewat generator (`create-vite`, `shadcn init`) yang dijalankan Juna sendiri; hanya file yang diubah Lev yang diketik ulang | Boilerplate tidak perlu diketik; `diff` tetap membuktikan hasilnya sama. Dipilih Juna |
| npm sebagai package manager frontend | Sudah terpasang di lokal dan runner CI, tanpa tool tambahan. Dipilih Juna |
| Tailwind v4 tanpa `tailwind.config.ts`; tema di `src/index.css` | Cara resmi v4 (CSS-first). Struktur folder di architecture diperbarui |
| Proxy Vite `/api` → `http://localhost:8080`, path tidak di-rewrite | Bentuknya sama dengan Caddy di production, jadi frontend selalu memanggil origin sendiri dan backend tidak perlu CORS |
| shadcn base `radix`, preset `nova` (Lucide + font Geist), warna `neutral` | Radix paling matang dan paling banyak contohnya; tema bisa diganti lewat variabel CSS |
| `tailwindcss`, `@tailwindcss/vite`, dan CLI `shadcn` di devDependencies | Semuanya dipakai saat build/dev saja. Kerentanan `npm audit` (ts-morph, deepmerge) hanya ada di CLI shadcn, sehingga dependency runtime 0 kerentanan |
| oxlint + Prettier, bukan ESLint | `typescript-eslint` 8.72.2 hanya mendukung `typescript <6.1.0`, sedangkan proyek memakai TypeScript 7; oxlint bawaan template, jauh lebih cepat, dan aturan React hooks + TypeScript sudah ada. Diputuskan Lev setelah Juna bilang lanjut; bisa diganti bila Juna ingin ESLint |
| Prettier memakai default (kutip ganda, titik koma), plus `prettier-plugin-tailwindcss` (`tailwindStylesheet` wajib di v4, `tailwindFunctions: cn, cva`) | Sama dengan format editor Juna; urutan class konsisten sehingga diff lebih bersih |
| `oxlint --deny-warnings` | Warning yang dibiarkan menumpuk lalu diabaikan; di CI warning ikut menggagalkan |
| Versi Node di `frontend/.nvmrc`, dibaca `setup-node` lewat `node-version-file` | Satu sumber versi untuk laptop (`nvm use`) dan CI |
| README dua bahasa: `README.md` (Inggris, tampil default di GitHub) dan `README.id.md`, saling bertaut di baris atas | Recruiter lokal dan luar negeri sama-sama bisa membaca; dipilih Juna. Konsekuensinya setiap perubahan ditulis di kedua file. `docs/` tetap berbahasa Indonesia |
| README T0.11 hanya cara menjalankan lokal; rationale arsitektur, alur demo, dan akun contoh masuk di T4.8 | Sesuai scope task; README tidak menjanjikan fitur yang belum ada |
| Router dan TanStack Query belum dipasang di T0.9 | Dipasang saat halaman pertama (login, T1.x/Fase 3) supaya tidak ada dependency yang belum dipakai |
| Email dinormalisasi (trim + huruf kecil) di aplikasi lewat `domain.NormalizeEmail`, dijaga `CHECK (email = lower(email))` | Dua lapis: kode yang lupa normalisasi ditolak DB. Lebih sederhana dari `citext` (extension) atau unique index `lower(email)` (query harus selalu memakai `lower()`). Dipilih Lev atas permintaan Juna (best practice) |
| `merchants.callback_url` nullable, `''` ditolak lewat `CHECK` | Register merchant tidak butuh endpoint webhook; diatur dari dashboard (US5.3), seperti Stripe/Midtrans. "Belum diatur" hanya punya satu bentuk (`NULL`); di Go jadi `*string`. Dipilih Lev atas permintaan Juna |
| Migration multi-statement tanpa `BEGIN`/`COMMIT` | PostgreSQL menjalankan beberapa statement dalam satu kiriman sebagai satu transaksi implisit; `BEGIN` manual membuat koneksi tertinggal di transaksi batal sehingga `migrate` gagal melepas lock |
| Interface repository ditulis saat usecase pemakainya dibuat (mulai T1.2), bukan di T1.1 | Interface Go sebaiknya dibentuk oleh kebutuhan pemakai; ditulis lebih awal berarti menebak method dan pola transaksinya |
| Entitas domain tanpa tag JSON | Response memakai DTO di handler, jadi `PasswordHash` dan hash API key tidak mungkin ikut terkirim |
| UUID tetap `github.com/google/uuid`, bukan package `uuid` standard library Go 1.27 | Std `uuid` (`New`, `NewV4`, `NewV7`, `Parse`) belum punya UUIDv5, padahal `reference_id` idempotency (T2.5) memakainya; satu tipe UUID di seluruh proyek. Pertimbangkan pindah bila std menambah v5 dan pgx/sqlc mendukungnya |

## Isu Terbuka

- `DATABASE_URL`: `pool_max_conns` tidak bisa ditaruh di URL selama migrate memakainya, karena driver `postgres` menolak dengan `unrecognized configuration parameter`. Bila pool perlu diatur, pisahkan lewat config.
- T1.2: panggil `domain.NormalizeEmail` di register dan login (juga sebelum validasi format), dan petakan pelanggaran `UNIQUE` email ke `409 EMAIL_ALREADY_EXISTS`.
- T1.8: konversi `NUMERIC(19,2)` ↔ `Money` di repository wajib menolak overflow. Batas `NUMERIC(19,2)` (±10^17 rupiah = 10^19 sen) lebih besar dari `int64` (±9,2 × 10^18 sen); dalam praktik tidak tercapai, tapi konversi harus mengembalikan error, bukan diam-diam terpotong.
- Fase 2 (create payment): `callback_url` merchant bisa `NULL`, sedangkan `payment_requests.callback_url` `NOT NULL`. Aturan: pakai `callback_url` dari request bila ada, selain itu default merchant; bila keduanya kosong, tolak dengan `422`.
- Konfirmasi format signature Midtrans ke dokumentasi resmi (T1.12).
- VPS dan domain dibutuhkan sebelum T4.6.
- T4.4: `go-redis` menulis log sendiri (bukan JSON) saat koneksi putus. Arahkan ke zap lewat `redis.SetLogger` bila log production harus seragam.
- T4.6: compose production terpisah (`APP_ENV=production`, secret dari `.env` VPS, tanpa port DB/Redis terbuka, `restart: unless-stopped`, image dari `ghcr.io`, healthcheck `api` lewat subcommand binary). Bila healthcheck memanggil `/health`, turunkan level log route itu ke debug supaya log tidak ramai.
- Pin image di Dockerfile dan compose ke digest (`@sha256:...`) bila ingin build reproducible; sekarang masih pakai tag. Dependabot (docker) sudah memantau tag di `backend/Dockerfile`; compose belum ikut dipantau.
- `npm audit` (tanpa `--omit=dev`) melaporkan kerentanan di CLI shadcn (devDependency); tidak ikut ke bundle.
- PRD menyebut React 19.2.x; yang terpasang 19.3.1 (terbaru, minor). Sesuaikan PRD bila perlu.
- CI belum punya path filter: perubahan frontend tetap menjalankan job backend dan sebaliknya. Pertimbangkan bila run mulai lambat; hati-hati dengan branch protection, karena job yang dilewati path filter tidak melapor status.
- Branch protection di GitHub (wajib CI hijau sebelum merge): run CI pertama sudah hijau, jadi bisa diaktifkan Juna kapan saja. Bila aktif, perubahan masuk lewat PR, bukan push langsung ke `main`.
- Repo GitHub masih private: recruiter tidak bisa membukanya, dan badge CI di README hanya tampil untuk akun yang punya akses. Jadikan public sebelum dipakai melamar (Settings → General → Danger Zone → Change visibility); pastikan dulu tidak ada secret di riwayat commit (`.env` tidak pernah di-commit, jadi seharusnya aman).
- Repo belum punya file `LICENSE`. Tanpa lisensi, orang lain secara hukum tidak boleh memakai ulang kodenya; untuk portfolio biasanya dipilih MIT. Putuskan sebelum T4.8.
- Mode development di container mencetak banner `[GIN-debug]`; wajar untuk lokal, hilang di production.
