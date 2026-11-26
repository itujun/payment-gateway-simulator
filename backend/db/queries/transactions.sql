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
