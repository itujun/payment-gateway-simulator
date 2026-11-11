-- name: CreateMerchant :one
-- balance tidak di-RETURNING: merchant baru selalu 0, dan konversi NUMERIC ke Money baru dibuat di T1.8.
INSERT INTO merchants (user_id, business_name, api_key_hash, api_key_prefix, webhook_secret_encrypted)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, business_name, api_key_hash, api_key_prefix, webhook_secret_encrypted, callback_url, created_at, updated_at;
