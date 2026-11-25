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
