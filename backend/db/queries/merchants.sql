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
