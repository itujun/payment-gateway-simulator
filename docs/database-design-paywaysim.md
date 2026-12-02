# Database Design: PayWaySim

*Turunan dari entitas di [PRD](https://claude.ai/artifact/7GiKc85zbaHJ93t2CSok6c) & [Tasks](https://claude.ai/artifact/HhDpxGWL4BCRttPMjGQ2LM) — PostgreSQL 18.x + Redis. Fokus pada skema data; keputusan struktur folder/layer aplikasi menyusul di tahap Arsitektur.*

---

## 1. Keputusan Desain

| Keputusan | Pilihan | Alasan |
|---|---|---|
| Primary key | `uuidv7()` (fungsi native PostgreSQL 18) | Time-ordered → locality index lebih baik dari UUIDv4 acak, tanpa bocorkan jumlah row seperti auto-increment. Tidak butuh extension tambahan, sudah built-in di PG18. |
| Tipe data uang | `NUMERIC(19,2)`, **bukan** `FLOAT`/`DOUBLE` | Floating point punya rounding error yang tidak bisa ditoleransi untuk data finansial — ini poin yang biasanya langsung dicek reviewer teknis. |
| Status/role/type | `TEXT` + `CHECK` constraint, bukan native Postgres `ENUM` | Lebih gampang di-evolve (tambah value baru = migration biasa) dibanding `ENUM` yang punya beberapa gotcha di `ALTER TYPE` dalam transaction. |
| Timestamp | Selalu `TIMESTAMPTZ` | Jangan pernah pakai `TIMESTAMP` naive untuk data aplikasi — `TIMESTAMPTZ` menghindari bug seputar timezone server vs klien. |
| Audit trail | Setiap perubahan saldo = baris baru di `transactions` (immutable ledger), bukan sekadar update angka | Saldo saat ini = hasil agregasi/snapshot, tapi histori lengkap selalu bisa direkonstruksi ulang. |
| Locking | Pessimistic (`SELECT ... FOR NO KEY UPDATE`) | Lebih sederhana untuk dibuktikan benar dibanding optimistic locking, dan kontensi pada wallet yang sama biasanya tidak setinggi itu. Detail di Bagian 5. |

## 2. Entity-Relationship Diagram

```mermaid
erDiagram
    USERS {
        uuid id PK
        text email UK
        text password_hash
        text role
        boolean is_active
    }
    WALLETS {
        uuid id PK
        uuid user_id FK
        numeric balance
    }
    MERCHANTS {
        uuid id PK
        uuid user_id FK
        text business_name
        text api_key_hash UK
        text api_key_prefix
        text webhook_secret_encrypted
        text callback_url
        numeric balance
    }
    REFRESH_TOKENS {
        uuid id PK
        uuid user_id FK
        text token_hash UK
        timestamptz expires_at
    }
    TOPUPS {
        uuid id PK
        uuid wallet_id FK
        text order_id UK
        numeric amount
        text status
    }
    PAYMENT_REQUESTS {
        uuid id PK
        uuid merchant_id FK
        uuid paid_by_user_id FK
        numeric amount
        text status
        timestamptz expires_at
    }
    TRANSACTIONS {
        uuid id PK
        uuid wallet_id FK
        uuid merchant_id FK
        uuid payment_request_id FK
        text type
        numeric amount
        numeric balance_after
        uuid reference_id
    }
    REFUNDS {
        uuid id PK
        uuid payment_request_id FK
        uuid merchant_id FK
        numeric amount
        text status
        text failure_code
        uuid reference_id
    }
    WEBHOOK_LOGS {
        uuid id PK
        uuid merchant_id FK
        uuid payment_request_id FK
        text event_type
        text status
        int attempt_count
    }

    USERS ||--o| WALLETS : "punya (role=user)"
    USERS ||--o| MERCHANTS : "adalah (role=merchant)"
    USERS ||--o{ REFRESH_TOKENS : punya
    USERS ||--o{ PAYMENT_REQUESTS : membayar
    MERCHANTS ||--o{ PAYMENT_REQUESTS : membuat
    MERCHANTS ||--o{ WEBHOOK_LOGS : menerima
    PAYMENT_REQUESTS ||--o{ WEBHOOK_LOGS : memicu
    MERCHANTS ||--o{ REFUNDS : mengajukan
    WALLETS ||--o{ TOPUPS : "top-up Midtrans"
    WALLETS ||--o{ TRANSACTIONS : "ledger entry"
    MERCHANTS ||--o{ TRANSACTIONS : "ledger entry"
    PAYMENT_REQUESTS ||--o{ TRANSACTIONS : menghasilkan
    PAYMENT_REQUESTS ||--o| REFUNDS : "bisa punya"
```

**Catatan penting:** `merchants` dan `wallets` sama-sama merujuk ke `users` secara 1:1 — bukan tabel yang berdiri sendiri dengan login terpisah. Satu baris `users` dengan `role='merchant'` punya pasangan baris di `merchants` (menyimpan API key, callback URL, balance); `role='user'` punya pasangan baris di `wallets`. Ini artinya login dashboard (email/password/JWT) dan autentikasi Payment API (API key) sengaja dipisah — sama seperti Midtrans/Xendit membedakan akses dashboard dari akses server-to-server.

## 3. Skema Tabel — Detail

**`users`**

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK | `uuidv7()` |
| email | TEXT UNIQUE NOT NULL | CHECK (email = lower(email)); aplikasi menormalisasi (trim + huruf kecil) sebelum simpan dan cari |
| password_hash | TEXT NOT NULL | Argon2id |
| role | TEXT NOT NULL | CHECK IN ('user','merchant','admin') |
| is_active | BOOLEAN NOT NULL DEFAULT true | untuk nonaktifkan akun (US5.5) |
| created_at, updated_at | TIMESTAMPTZ | |

**`wallets`** (1:1 dengan `users` ber-role `user`)

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK | |
| user_id | UUID UNIQUE NOT NULL FK → users | |
| balance | NUMERIC(19,2) NOT NULL DEFAULT 0 | CHECK (balance >= 0) |
| updated_at | TIMESTAMPTZ | |

**`merchants`** (1:1 dengan `users` ber-role `merchant`)

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK | |
| user_id | UUID UNIQUE NOT NULL FK → users | |
| business_name | TEXT NOT NULL | |
| api_key_hash | TEXT UNIQUE NOT NULL | SHA-256 dari API key acak berentropi tinggi. Argon2id tidak cocok di sini karena hash dipakai untuk lookup |
| api_key_prefix | TEXT NOT NULL | Potongan awal key untuk ditampilkan di dashboard |
| webhook_secret_encrypted | TEXT NOT NULL | Secret HMAC per merchant, terenkripsi AES-256-GCM. Tidak bisa di-hash karena nilai aslinya dibutuhkan untuk signing |
| callback_url | TEXT, nullable | Default webhook target; NULL sampai diatur dari dashboard (US5.3). CHECK (callback_url <> '') |
| balance | NUMERIC(19,2) NOT NULL DEFAULT 0 | CHECK (balance >= 0) |

**`topups`** (top-up via Midtrans; top-up simulasi tidak memakai tabel ini)

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK | Dipakai sebagai `reference_id` di ledger |
| wallet_id | UUID NOT NULL FK → wallets | |
| order_id | TEXT UNIQUE NOT NULL | Dikirim ke Midtrans dan menjadi kunci pencocokan notifikasi. Diisi `id::text` (UUIDv7, 36 karakter) di query yang sama. CHECK panjang 1–50 (batas Midtrans); Midtrans menerima `order_id` ganda, jadi keunikan hanya dijaga UNIQUE ini |
| amount | NUMERIC(19,2) NOT NULL | CHECK (amount > 0 AND amount = trunc(amount)), rupiah utuh |
| status | TEXT NOT NULL DEFAULT 'pending' | pending / paid / failed / expired; sama dengan `domain.TopupStatus` |
| snap_token | TEXT | Token Snap (untuk popup snap.js); terisi bersamaan dengan `redirect_url` |
| redirect_url | TEXT | URL pembayaran Snap |
| paid_at | TIMESTAMPTZ | Terisi tepat saat status `paid` |

*Constraint:* `chk_topups_payment_session` (`snap_token` dan `redirect_url` sama-sama NULL atau sama-sama terisi), `chk_topups_paid_at` (`paid_at` terisi ⇔ status `paid`). `created_at` dari database juga menjadi awal masa berlaku sesi Snap (60 menit).

Notifikasi Midtrans bisa datang lebih dari sekali. Saldo hanya dikredit saat transisi `pending → paid` di bawah lock baris ini, jadi notifikasi ganda tidak menambah saldo dua kali. Sesi Snap disimpan dan status `failed` ditulis lewat `UPDATE ... WHERE status = 'pending'`, jadi status final tidak pernah ditimpa.

**`payment_requests`**

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK | |
| merchant_id | UUID NOT NULL FK → merchants | |
| amount | NUMERIC(19,2) NOT NULL | CHECK (amount > 0) |
| description | TEXT | NULL = tanpa deskripsi; CHECK 1–255 karakter |
| callback_url | TEXT NOT NULL | Dari request create atau default merchant, disalin saat create; CHECK tidak kosong |
| status | TEXT NOT NULL DEFAULT 'pending' | pending / paid / expired / refunded |
| paid_by_user_id | UUID FK → users | NULL sampai dibayar |
| expires_at | TIMESTAMPTZ NOT NULL | dari TTL configurable (PRD Bagian 9.3) |
| paid_at | TIMESTAMPTZ | |

*Constraint:* `chk_payment_requests_expiry` (`expires_at > created_at`; batas TTL 5 menit–7 hari tidak di-CHECK karena kebijakan, dicek usecase), `chk_payment_requests_paid` (`paid_by_user_id` dan `paid_at` terisi bersamaan, tepat untuk status `paid`/`refunded`). Invoice yang masih `pending` setelah `expires_at` sudah tidak bisa dibayar (`PaymentRequest.IsExpired`), walau scanner auto-expire belum mengubah statusnya.

**`transactions`** (ledger utama — audit trail semua pergerakan saldo)

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK | |
| wallet_id | UUID FK → wallets, nullable | |
| merchant_id | UUID FK → merchants, nullable | |
| payment_request_id | UUID FK → payment_requests, nullable | wajib terisi untuk payment/refund dan NULL untuk jenis lain (`chk_transactions_payment_request`); ditambah lewat `ALTER TABLE` di 000009 bersama `payment_requests` (000007 dibuat tanpa kolom ini) |
| type | TEXT NOT NULL | topup / topup_simulated / transfer_in / transfer_out / payment_in / payment_out / refund_in / refund_out |
| amount | NUMERIC(19,2) NOT NULL | selalu positif — arah ditentukan `type` |
| balance_after | NUMERIC(19,2) NOT NULL | snapshot saldo setelah entry ini, memudahkan audit tanpa replay penuh; CHECK (balance_after >= 0) |
| reference_id | UUID NOT NULL | mengaitkan baris-baris dari satu event yang sama (mis. dua sisi transfer); `UNIQUE (reference_id, type)` menjadi backstop idempotency |

*Constraint penting:* `CHECK ((wallet_id IS NOT NULL AND merchant_id IS NULL) OR (wallet_id IS NULL AND merchant_id IS NOT NULL))` — tepat satu pemilik per baris ("exclusive arc"), supaya satu tabel ini bisa jadi sumber tunggal untuk "semua transaksi" di admin panel (US5.1) tanpa perlu UNION dua tabel berbeda.

*Satu baris per jenis per invoice:* UNIQUE parsial `uq_transactions_payment_request_type` `(payment_request_id, type) WHERE payment_request_id IS NOT NULL`, jadi invoice tidak bisa dibayar atau di-refund dua kali walau `reference_id` berbeda; sekaligus index pencarian ledger per invoice.

*Append-only:* trigger `trg_transactions_append_only` (level statement) menolak setiap `UPDATE`, `DELETE`, dan `TRUNCATE`, termasuk dari pemilik tabel. Koreksi dicatat sebagai baris baru. Aplikasi Go membaca `NUMERIC(19,2)` lewat `moneyFromNumeric` di repository: nilai yang tidak muat di `int64` sen (NUMERIC(19,2) menampung sampai ±10^19 sen) dikembalikan sebagai error, bukan dipotong.

**`refunds`**

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK | |
| payment_request_id | UUID NOT NULL FK → payment_requests | |
| merchant_id | UUID NOT NULL FK → merchants | denormalized untuk query tanpa join |
| amount | NUMERIC(19,2) NOT NULL | MVP: selalu sama dengan amount payment (refund penuh, bukan partial) |
| status | TEXT NOT NULL | succeeded / failed, tanpa default dan tanpa `pending` (refund diproses sinkron, T2.9) |
| reason | TEXT | 1–255 karakter; NULL bila merchant tidak mengisinya |
| failure_code | TEXT | insufficient_merchant_balance / wallet_balance_limit; terisi tepat untuk `failed` (`chk_refunds_failure`) |
| reference_id | UUID NOT NULL UNIQUE | dari Idempotency-Key (sama dengan ledger refund); backstop retry, juga untuk refund `failed` yang tidak punya baris ledger |
| created_at | TIMESTAMPTZ NOT NULL DEFAULT now() | sekaligus waktu diproses (kolom `processed_at` rencana awal tidak dibuat) |

*Refund sinkron (T2.9):* baris ditulis sekali, di transaction yang sama dengan perpindahan uangnya, langsung dengan hasil akhirnya. Permintaan yang ditolak sebelum dicoba (bukan milik merchant, belum dibayar, sudah di-refund) tidak menjadi baris. UNIQUE parsial `uq_refunds_succeeded` `(payment_request_id) WHERE status = 'succeeded'`: paling banyak satu refund sukses per invoice, refund `failed` boleh berulang. Lapisan "refund penuh sekali" ada tiga: status invoice `refunded` di bawah lock, `uq_refunds_succeeded`, dan `uq_transactions_payment_request_type`.

**`webhook_logs`** (pengiriman keluar: PayWaySim → merchant)

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK DEFAULT uuidv7() | sekaligus ID event yang dikirim ke merchant (untuk membuang kiriman ganda) |
| merchant_id | UUID NOT NULL FK → merchants | |
| payment_request_id | UUID NOT NULL FK → payment_requests | ketiga jenis event menyangkut satu invoice; UNIQUE parsial `uq_webhook_logs_payment_succeeded` untuk `payment.succeeded` |
| event_type | TEXT NOT NULL | payment.succeeded / refund.succeeded / refund.failed |
| payload | JSONB NOT NULL | bagian `data` event saja (objek JSON, dari package `webhookevent`); amplop `{id, type, created_at, data}` disusun worker dari kolom baris ini saat mengirim |
| target_url | TEXT NOT NULL | disalin dari `payment_requests.callback_url` saat event dibuat |
| status | TEXT NOT NULL DEFAULT 'pending' | pending / delivered / retrying / failed |
| attempt_count | INT NOT NULL DEFAULT 0 | |
| next_retry_at | TIMESTAMPTZ DEFAULT now() | kapan job jatuh tempo; juga dimajukan saat job diklaim, supaya job dari worker yang crash diambil ulang; NULL setelah final (`chk_webhook_logs_schedule`) |
| last_attempted_at | TIMESTAMPTZ | |
| response_status_code | INT | HTTP status dari endpoint merchant di percobaan terakhir |
| last_error | TEXT | ringkasan error percobaan terakhir, tanpa secret |
| delivered_at | TIMESTAMPTZ | terisi tepat saat `delivered` (`chk_webhook_logs_delivered`) |
| created_at, updated_at | TIMESTAMPTZ NOT NULL | |

**`refresh_tokens`**

| Kolom | Tipe | Keterangan |
|---|---|---|
| id | UUID PK | |
| user_id | UUID NOT NULL FK → users | |
| token_hash | TEXT UNIQUE NOT NULL | hash, bukan plaintext |
| expires_at | TIMESTAMPTZ NOT NULL | |
| revoked | BOOLEAN NOT NULL DEFAULT false | |

## 4. DDL Lengkap

```sql
CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    email TEXT NOT NULL UNIQUE CONSTRAINT chk_users_email_lowercase CHECK (email = lower(email)),
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('user', 'merchant', 'admin')),
    is_active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE wallets (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    user_id UUID NOT NULL UNIQUE REFERENCES users(id),
    balance NUMERIC(19,2) NOT NULL DEFAULT 0 CHECK (balance >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE merchants (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    user_id UUID NOT NULL UNIQUE REFERENCES users(id),
    business_name TEXT NOT NULL,
    api_key_hash TEXT NOT NULL UNIQUE,
    api_key_prefix TEXT NOT NULL,
    webhook_secret_encrypted TEXT NOT NULL,
    callback_url TEXT CONSTRAINT chk_merchants_callback_url_not_empty CHECK (callback_url <> ''),
    balance NUMERIC(19,2) NOT NULL DEFAULT 0 CHECK (balance >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE refresh_tokens (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    user_id UUID NOT NULL REFERENCES users(id),
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_refresh_tokens_user_id ON refresh_tokens(user_id);

CREATE TABLE topups (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    wallet_id UUID NOT NULL REFERENCES wallets(id),
    order_id TEXT NOT NULL UNIQUE CHECK (char_length(order_id) BETWEEN 1 AND 50),
    amount NUMERIC(19,2) NOT NULL CHECK (amount > 0 AND amount = trunc(amount)),
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'paid', 'failed', 'expired')),
    snap_token TEXT,
    redirect_url TEXT,
    paid_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_topups_payment_session CHECK ((snap_token IS NULL) = (redirect_url IS NULL)),
    CONSTRAINT chk_topups_paid_at CHECK ((status = 'paid') = (paid_at IS NOT NULL))
);
CREATE INDEX idx_topups_wallet_id ON topups(wallet_id, created_at DESC);

CREATE TABLE payment_requests (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    amount NUMERIC(19,2) NOT NULL CHECK (amount > 0),
    description TEXT,
    callback_url TEXT NOT NULL CHECK (callback_url <> ''),
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'paid', 'expired', 'refunded')),
    paid_by_user_id UUID REFERENCES users(id),
    expires_at TIMESTAMPTZ NOT NULL,
    paid_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_payment_requests_expiry CHECK (expires_at > created_at),
    CONSTRAINT chk_payment_requests_paid CHECK (
        (paid_at IS NULL) = (paid_by_user_id IS NULL) AND
        (status IN ('paid', 'refunded')) = (paid_at IS NOT NULL)
    )
);
CREATE INDEX idx_payment_requests_merchant_id ON payment_requests(merchant_id, created_at DESC);
CREATE INDEX idx_payment_requests_expires_at
    ON payment_requests(expires_at) WHERE status = 'pending';

CREATE TABLE transactions (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    wallet_id UUID REFERENCES wallets(id),
    merchant_id UUID REFERENCES merchants(id),
    -- Ditambah lewat ALTER TABLE di 000009, setelah payment_requests ada.
    payment_request_id UUID REFERENCES payment_requests(id),
    type TEXT NOT NULL CHECK (type IN (
        'topup', 'topup_simulated', 'transfer_in', 'transfer_out',
        'payment_in', 'payment_out', 'refund_in', 'refund_out'
    )),
    amount NUMERIC(19,2) NOT NULL CHECK (amount > 0),
    balance_after NUMERIC(19,2) NOT NULL CHECK (balance_after >= 0),
    reference_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_exactly_one_owner CHECK (
        (wallet_id IS NOT NULL AND merchant_id IS NULL) OR
        (wallet_id IS NULL AND merchant_id IS NOT NULL)
    ),
    CONSTRAINT uq_transactions_reference_type UNIQUE (reference_id, type),
    -- Ditambah lewat ALTER TABLE di 000009.
    CONSTRAINT chk_transactions_payment_request CHECK (
        (type IN ('payment_in', 'payment_out', 'refund_in', 'refund_out')) = (payment_request_id IS NOT NULL)
    )
);
CREATE INDEX idx_transactions_wallet_id ON transactions(wallet_id, created_at DESC);
CREATE INDEX idx_transactions_merchant_id ON transactions(merchant_id, created_at DESC);
CREATE UNIQUE INDEX uq_transactions_payment_request_type
    ON transactions(payment_request_id, type) WHERE payment_request_id IS NOT NULL;

CREATE FUNCTION reject_transactions_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'transactions is append-only: % is not allowed', TG_OP;
END;
$$;
CREATE TRIGGER trg_transactions_append_only
    BEFORE UPDATE OR DELETE OR TRUNCATE ON transactions
    FOR EACH STATEMENT EXECUTE FUNCTION reject_transactions_change();

CREATE TABLE refunds (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    payment_request_id UUID NOT NULL REFERENCES payment_requests(id),
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    amount NUMERIC(19,2) NOT NULL CHECK (amount > 0),
    status TEXT NOT NULL CHECK (status IN ('succeeded', 'failed')),
    reason TEXT CHECK (char_length(reason) BETWEEN 1 AND 255),
    failure_code TEXT CHECK (failure_code IN ('insufficient_merchant_balance', 'wallet_balance_limit')),
    reference_id UUID NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_refunds_failure CHECK ((status = 'failed') = (failure_code IS NOT NULL))
);
-- Satu payment hanya boleh punya satu refund sukses; refund yang failed boleh diulang.
CREATE UNIQUE INDEX uq_refunds_succeeded ON refunds(payment_request_id) WHERE status = 'succeeded';
CREATE INDEX idx_refunds_merchant_id ON refunds(merchant_id, created_at DESC);
CREATE INDEX idx_refunds_payment_request_id ON refunds(payment_request_id);

CREATE TABLE webhook_logs (
    -- Sekaligus ID event yang dikirim ke merchant, supaya merchant bisa membuang kiriman ganda.
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    -- Ketiga jenis event menyangkut satu invoice.
    payment_request_id UUID NOT NULL REFERENCES payment_requests(id),
    -- Nilainya harus sama dengan domain.WebhookEventType (dijaga integration test repository).
    event_type TEXT NOT NULL
        CHECK (event_type IN ('payment.succeeded', 'refund.succeeded', 'refund.failed')),
    -- Bagian data event saja. Amplop (id, type, created_at) disusun worker dari kolom baris ini.
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    -- Disalin dari callback_url invoice saat event dibuat.
    target_url TEXT NOT NULL CHECK (target_url <> ''),
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'delivered', 'retrying', 'failed')),
    attempt_count INT NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    -- Kapan event boleh diambil worker. Event baru langsung jatuh tempo; NULL setelah final.
    next_retry_at TIMESTAMPTZ DEFAULT now(),
    last_attempted_at TIMESTAMPTZ,
    -- Status HTTP dari merchant di percobaan terakhir; NULL bila tidak ada jawaban.
    response_status_code INT,
    last_error TEXT,
    delivered_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Hanya event yang masih menunggu dikirim yang punya jadwal.
    CONSTRAINT chk_webhook_logs_schedule CHECK (
        (status IN ('pending', 'retrying')) = (next_retry_at IS NOT NULL)
    ),
    CONSTRAINT chk_webhook_logs_delivered CHECK ((status = 'delivered') = (delivered_at IS NOT NULL))
);

-- Worker mencari event yang jatuh tempo, paling lama lebih dulu. Event final tidak masuk index.
CREATE INDEX idx_webhook_logs_due ON webhook_logs(next_retry_at) WHERE status IN ('pending', 'retrying');
-- Untuk daftar webhook per merchant, terbaru lebih dulu (dashboard merchant).
CREATE INDEX idx_webhook_logs_merchant_id ON webhook_logs(merchant_id, created_at DESC);
-- Event terbaru per invoice di daftar invoice dashboard merchant (migration 000012, T2.16b-1).
CREATE INDEX idx_webhook_logs_payment_request ON webhook_logs(payment_request_id, created_at DESC, id DESC);
-- Satu invoice paling banyak punya satu event payment.succeeded, walaupun kode aplikasi salah.
-- Event refund tidak dibatasi di sini (refund yang gagal boleh dicoba lagi).
CREATE UNIQUE INDEX uq_webhook_logs_payment_succeeded
    ON webhook_logs(payment_request_id) WHERE event_type = 'payment.succeeded';
```

## 5. Strategi Konkurensi & Locking

Pola dasar untuk **semua** operasi yang mengubah saldo (top-up, transfer, payment, refund): kunci baris dengan `SELECT ... FOR NO KEY UPDATE` di dalam satu DB transaction sebelum membaca/mengubah saldo.

**Kenapa bukan `FOR UPDATE`:** `FOR UPDATE` juga memblokir `FOR KEY SHARE`, yaitu lock yang diambil PostgreSQL saat mengecek foreign key. Akibatnya `INSERT` baris anak ber-FK ke wallet ikut tertahan. `FOR NO KEY UPDATE` tetap mencegah dua transaksi mengubah saldo bersamaan, tanpa efek samping itu, karena kolom `id` tidak pernah berubah.

**Urutan lock antar tabel:** jalur invoice (checkout, refund) `payment_requests → wallets → merchants`; top-up `topups → wallets`; auth `users → refresh_tokens`. Kunci induk sebelum `INSERT` anak ber-FK.

```sql
BEGIN;

-- Transfer P2P melibatkan DUA wallet — kunci dalam urutan ID yang KONSISTEN
-- (mis. selalu ID lebih kecil dulu), apa pun arah transfernya
SELECT balance FROM wallets WHERE id = $id_lebih_kecil FOR NO KEY UPDATE;
SELECT balance FROM wallets WHERE id = $id_lebih_besar FOR NO KEY UPDATE;

-- cek saldo cukup di application code, lalu:
UPDATE wallets SET balance = balance - $amount, updated_at = now()
    WHERE id = $pengirim_id;
UPDATE wallets SET balance = balance + $amount, updated_at = now()
    WHERE id = $penerima_id;

INSERT INTO transactions (wallet_id, type, amount, balance_after, reference_id)
    VALUES ($pengirim_id, 'transfer_out', $amount, $saldo_baru_pengirim, $ref_id);
INSERT INTO transactions (wallet_id, type, amount, balance_after, reference_id)
    VALUES ($penerima_id, 'transfer_in', $amount, $saldo_baru_penerima, $ref_id);

COMMIT;
```

**Kenapa urutan locking harus konsisten:** kalau dua transfer terjadi bersamaan antara wallet A dan B tapi arah berlawanan (A→B dan B→A), dan masing-masing mengunci wallet dalam urutan berbeda, keduanya bisa saling menunggu selamanya (**deadlock**). Solusi standarnya: selalu kunci wallet dengan ID lebih kecil dulu, terlepas dari arah transfernya. Ini detail yang gampang terlewat tapi sering jadi pembeda antara "paham transaction" dan "paham transaction secara mendalam."

Constraint `balance >= 0` di level database (Bagian 4) adalah lapisan pertahanan kedua — kalaupun ada bug di application code, database akan menolak update yang membuat saldo negatif.

## 6. Desain Redis — Idempotency-Key

```
Key:   idempotency:{user_id}:{endpoint}:{idempotency_key}
Value: hash Redis { status: "processing" | "completed", request_hash, lease (hanya saat processing), response_code, content_type, response_body }
TTL:   processing ±60 detik, completed 24 jam
```

Alur:
1. Request masuk dengan header `Idempotency-Key`. Header kosong → `400`.
2. Hitung `request_hash` = SHA-256 dari path param + body kanonik. Path param = nilai parameter route (mis. `:id`), bukan path lengkap: nama endpoint di key sudah membedakan operasi, dan satu endpoint boleh punya dua pintu (create payment lewat API key dan dashboard) yang harus saling memutar ulang.
3. Skrip Lua atomik (setara `SET NX`, mencegah race antara dua request dengan key sama) mencoba membuat key. Kalau key sudah ada:
   - `request_hash` berbeda → `422 IDEMPOTENCY_KEY_REUSED`.
   - status `processing` → `409 IDEMPOTENCY_IN_PROGRESS`.
   - status `completed` → kembalikan response tersimpan, tanpa proses ulang.
4. Kalau key berhasil dibuat → proses request, lalu simpan hasil deterministik (2xx, 422) sebagai `completed`. Hasil lain menghapus key supaya client bisa retry. Menyimpan dan menghapus hanya berhasil bila `lease` (kode acak yang dibuat saat key dicatat) cocok, jadi request lambat yang catatannya sudah kedaluwarsa tidak bisa menimpa atau menghapus catatan milik retry yang sedang berjalan.
5. Backstop: `reference_id = UUIDv5(user_id + endpoint + key)` dicek di dalam DB transaction dan ditegakkan `UNIQUE (reference_id, type)`, untuk kasus Redis kehilangan key.

## 7. Urutan Migrasi

Mengikuti dependency foreign key, sesuai konvensi `golang-migrate`. Nomor 1-10 sudah ada di repo; sisanya rencana, dan nomornya bergeser bila ada migration perubahan di tengah jalan:

1. `000001_create_users`
2. `000002_create_wallets`
3. `000003_create_merchants`
4. `000004_enforce_lowercase_email` (T1.1)
5. `000005_make_merchant_callback_url_optional` (T1.1)
6. `000006_create_refresh_tokens` (T1.3a)
7. `000007_create_transactions` (T1.8, tanpa `payment_request_id`)
8. `000008_create_topups` (T1.13a)
9. `000009_create_payment_requests` (T2.1, sekaligus `ALTER TABLE transactions ADD COLUMN payment_request_id` + CHECK + UNIQUE parsial)
10. `000010_create_webhook_logs` (T2.7a; dikerjakan sebelum refund, seperti PaySim)
11. `000011_create_refunds` (T2.9)
12. `000012_add_webhook_logs_payment_request_index` (T2.16b-1)

## 8. Langkah Selanjutnya

1. Desain arsitektur — struktur layer/folder, pembagian package, keputusan detail implementasi (GORM vs sqlc+pgx, dsb.)
2. Mulai eksekusi Tasks dari Fase 0
