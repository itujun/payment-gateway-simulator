-- name: CreateMerchant :one
INSERT INTO merchants (user_id, business_name, api_key_hash, api_key_prefix, webhook_secret_encrypted)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, business_name, api_key_hash, api_key_prefix, webhook_secret_encrypted, callback_url, balance, created_at, updated_at;
