-- name: CreateMerchant :one
INSERT INTO merchants (user_id, business_name, api_key_hash, api_key_prefix, webhook_secret_encrypted)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, business_name, api_key_hash, api_key_prefix, webhook_secret_encrypted, callback_url, balance, created_at, updated_at;

-- name: GetMerchantByAPIKeyHash :one
-- Payment API mencari merchant lewat hash API key (index UNIQUE api_key_hash). Status akun
-- ikut dibaca dalam query yang sama, supaya akun nonaktif bisa ditolak tanpa query kedua.
SELECT sqlc.embed(m), u.is_active
FROM merchants AS m
JOIN users AS u ON u.id = m.user_id
WHERE m.api_key_hash = $1;

-- name: LockMerchantByUserID :one
-- Mengunci baris merchant sampai transaction selesai, lalu membaca status akun pemiliknya.
-- OF m: yang dikunci hanya baris merchants; baris users cukup dibaca.
SELECT sqlc.embed(m), u.is_active
FROM merchants AS m
JOIN users AS u ON u.id = m.user_id
WHERE m.user_id = $1
FOR NO KEY UPDATE OF m;

-- name: UpdateMerchantAPIKey :exec
-- Hanya dipanggil setelah LockMerchantByUserID di transaction yang sama.
-- updated_at diisi di sini karena tabel merchants tidak punya trigger untuk itu.
UPDATE merchants
SET api_key_hash = $2, api_key_prefix = $3, updated_at = now()
WHERE id = $1;

-- name: GetMerchantByUserID :one
-- Profil merchant milik akun userID (dari token login atau API key), beserta status akun
-- pemiliknya dalam satu query. Tanpa lock: dipakai untuk membaca, mis. callback default saat
-- membuat payment request.
SELECT sqlc.embed(m), u.is_active
FROM merchants AS m
JOIN users AS u ON u.id = m.user_id
WHERE m.user_id = $1;

-- name: LockMerchantByID :one
-- Checkout (T2.4): mengunci baris merchant penerima pembayaran, lalu membaca status akun
-- pemiliknya. OF m: baris users cukup dibaca, sama dengan LockWalletByID.
SELECT sqlc.embed(m), u.is_active
FROM merchants AS m
JOIN users AS u ON u.id = m.user_id
WHERE m.id = $1
FOR NO KEY UPDATE OF m;

-- name: UpdateMerchantBalance :exec
-- Hanya dipanggil setelah LockMerchantByID di transaction yang sama.
-- updated_at diisi di sini karena tabel merchants tidak punya trigger untuk itu.
UPDATE merchants
SET balance = $2, updated_at = now()
WHERE id = $1;

-- name: UpdateMerchantCallbackURL :one
-- Hanya dipanggil setelah LockMerchantByUserID di transaction yang sama. Invoice yang sudah ada
-- menyimpan callback_url sendiri, jadi callback default baru hanya berlaku untuk invoice berikutnya.
-- Cast ::text supaya parameternya string, bukan *string: callback dari dashboard selalu terisi.
-- updated_at diisi di sini karena tabel merchants tidak punya trigger untuk itu.
UPDATE merchants
SET callback_url = sqlc.arg('callback_url')::text, updated_at = now()
WHERE id = sqlc.arg('id')
RETURNING *;
