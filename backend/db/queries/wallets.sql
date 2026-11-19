-- name: CreateWallet :exec
INSERT INTO wallets (user_id)
VALUES ($1);

-- name: GetWalletByUserID :one
-- Status akun ikut dibaca dalam query yang sama, supaya akun nonaktif bisa ditolak tanpa query kedua.
-- Tanpa lock: hanya membaca. Saldo yang tampil adalah nilai terakhir yang sudah di-COMMIT.
SELECT sqlc.embed(w), u.is_active
FROM wallets AS w
JOIN users AS u ON u.id = w.user_id
WHERE w.user_id = $1;
