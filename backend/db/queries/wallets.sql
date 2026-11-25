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

-- name: GetWalletIDByUserID :one
-- Tanpa lock: ID wallet tidak pernah berubah, jadi aman dibaca sebelum baris dikunci.
SELECT id
FROM wallets
WHERE user_id = $1;

-- name: LockWalletByID :one
-- Mengunci baris wallet sampai transaction selesai, lalu membaca saldo terbarunya.
-- OF w: yang dikunci hanya baris wallets; status akun cukup dibaca, baris users tidak dikunci.
SELECT sqlc.embed(w), u.is_active
FROM wallets AS w
JOIN users AS u ON u.id = w.user_id
WHERE w.id = $1
FOR NO KEY UPDATE OF w;

-- name: LockWalletByUserID :one
-- Sama dengan LockWalletByID, tapi dicari lewat pemilik (user_id UNIQUE). Untuk mutasi satu wallet
-- (top-up): mencari dan mengunci cukup satu query, tanpa membaca ID wallet lebih dulu.
SELECT sqlc.embed(w), u.is_active
FROM wallets AS w
JOIN users AS u ON u.id = w.user_id
WHERE w.user_id = $1
FOR NO KEY UPDATE OF w;

-- name: UpdateWalletBalance :exec
-- Hanya dipanggil setelah LockWalletByID di transaction yang sama.
-- updated_at diisi di sini karena tabel wallets tidak punya trigger untuk itu.
UPDATE wallets
SET balance = $2, updated_at = now()
WHERE id = $1;
