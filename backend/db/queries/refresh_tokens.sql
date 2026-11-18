-- name: CreateRefreshToken :exec
INSERT INTO refresh_tokens (user_id, token_hash, expires_at)
VALUES ($1, $2, $3);

-- name: GetRefreshTokenByHash :one
-- Pencarian ini memakai indeks dari constraint UNIQUE token_hash.
SELECT * FROM refresh_tokens
WHERE token_hash = $1;

-- name: RevokeRefreshToken :execrows
-- Hanya mencabut token yang belum dicabut. Hasil 0 baris berarti token itu sudah pernah dipakai.
UPDATE refresh_tokens
SET revoked = true
WHERE id = $1 AND NOT revoked;

-- name: RevokeRefreshTokenByHash :exec
-- Logout: mencabut satu sesi. Token yang tidak dikenal atau sudah dicabut tidak mengubah apa pun.
UPDATE refresh_tokens
SET revoked = true
WHERE token_hash = $1 AND NOT revoked;

-- name: RevokeUserRefreshTokens :exec
-- Mencabut semua sesi milik satu user (memakai indeks user_id).
UPDATE refresh_tokens
SET revoked = true
WHERE user_id = $1 AND NOT revoked;
