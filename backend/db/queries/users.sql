-- name: CreateUser :one
INSERT INTO users (email, password_hash, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetUserByEmail :one
-- Email dicari persis seperti tersimpan, jadi pemanggil wajib menormalisasinya dulu.
-- Pencarian ini memakai indeks dari constraint UNIQUE email.
SELECT * FROM users
WHERE email = $1;
