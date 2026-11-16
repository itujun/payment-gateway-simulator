-- name: CreateUser :one
INSERT INTO users (email, password_hash, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetUserByEmail :one
-- Email dicari persis seperti tersimpan, jadi pemanggil wajib menormalisasinya dulu.
-- Pencarian ini memakai indeks dari constraint UNIQUE email.
SELECT * FROM users
WHERE email = $1;

-- name: LockUserByID :one
-- Mengunci baris user sampai transaksi selesai, supaya perubahan refresh token milik user ini
-- berjalan bergiliran (urutan lock auth: users -> refresh_tokens).
-- FOR NO KEY UPDATE tidak menghalangi INSERT anak ber-FK, yang hanya butuh FOR KEY SHARE.
SELECT * FROM users
WHERE id = $1
FOR NO KEY UPDATE;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = $1;
