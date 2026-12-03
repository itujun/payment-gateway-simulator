-- name: CreateWalletTransaction :one
-- Satu baris ledger milik wallet user (merchant_id NULL).
INSERT INTO transactions (wallet_id, type, amount, balance_after, reference_id)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: ListTransactionsByReference :many
-- Semua baris dari satu event, mis. dua sisi transfer. Dipakai untuk mengenali event yang
-- sudah tercatat (backstop idempotency).
SELECT *
FROM transactions
WHERE reference_id = $1
ORDER BY type;

-- name: ListWalletTransactions :many
-- Satu halaman riwayat wallet, terbaru lebih dulu. Parameter NULL berarti tidak dibatasi.
-- Batas waktu memakai COALESCE, bukan "$x IS NULL OR ...": dengan OR, PostgreSQL tidak bisa memakai
-- batas itu untuk melompat di index idx_transactions_wallet_id saat prepared statement memakai plan
-- generik, sehingga halaman yang jauh tetap membaca semua baris yang lebih baru.
SELECT *
FROM transactions
WHERE wallet_id = sqlc.arg('wallet_id')::uuid
  AND (sqlc.narg('types')::text[] IS NULL OR type = ANY (sqlc.narg('types')::text[]))
  AND created_at >= COALESCE(sqlc.narg('created_from')::timestamptz, '-infinity')
  AND created_at < COALESCE(sqlc.narg('created_to')::timestamptz, 'infinity')
  -- Keyset (cursor): hanya baris yang urutannya sesudah baris terakhir halaman sebelumnya.
  -- Baris pertama memberi index batas atas; baris kedua memutus seri created_at yang sama lewat id.
  AND created_at <= COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity')
  AND (created_at, id) < (
      COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity'),
      COALESCE(sqlc.narg('before_id')::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff')
  )
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('row_limit');

-- name: CreatePaymentRequestTransaction :one
-- Satu baris ledger yang terkait invoice (payment_* dan refund_*): milik wallet ATAU merchant
-- (chk_exactly_one_owner), dengan payment_request_id terisi (chk_transactions_payment_request).
INSERT INTO transactions (wallet_id, merchant_id, type, amount, balance_after, reference_id, payment_request_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetPaymentRequestTransaction :one
-- Baris ledger satu jenis untuk satu invoice. Paling banyak satu, dijaga UNIQUE parsial
-- uq_transactions_payment_request_type.
SELECT *
FROM transactions
WHERE payment_request_id = @payment_request_id::uuid AND type = @type;

-- name: ListAdminTransactions :many
-- Daftar transaksi admin (T2.17d): satu halaman seluruh ledger, terbaru lebih dulu, beserta email
-- pemiliknya. Tepat satu dari wallet_id dan merchant_id terisi (chk_exactly_one_owner), jadi tepat
-- satu LEFT JOIN yang menemukan barisnya, dan COALESCE memilih user pemilik wallet atau merchant itu.
-- Filter NULL berarti tidak dibatasi. Batas waktu dan keyset memakai pola COALESCE yang sama dengan
-- ListWalletTransactions, supaya idx_transactions_created_at tetap dipakai untuk melompat.
SELECT sqlc.embed(t), u.email AS owner_email
FROM transactions AS t
LEFT JOIN wallets AS w ON w.id = t.wallet_id
LEFT JOIN merchants AS m ON m.id = t.merchant_id
JOIN users AS u ON u.id = COALESCE(w.user_id, m.user_id)
WHERE (sqlc.narg('wallet_id')::uuid IS NULL OR t.wallet_id = sqlc.narg('wallet_id'))
  AND (sqlc.narg('merchant_id')::uuid IS NULL OR t.merchant_id = sqlc.narg('merchant_id'))
  AND (sqlc.narg('types')::text[] IS NULL OR t.type = ANY (sqlc.narg('types')::text[]))
  AND t.created_at >= COALESCE(sqlc.narg('created_from')::timestamptz, '-infinity')
  AND t.created_at < COALESCE(sqlc.narg('created_to')::timestamptz, 'infinity')
  AND t.created_at <= COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity')
  AND (t.created_at, t.id) < (
      COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity'),
      COALESCE(sqlc.narg('before_id')::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff')
  )
ORDER BY t.created_at DESC, t.id DESC
LIMIT sqlc.arg('row_limit');
