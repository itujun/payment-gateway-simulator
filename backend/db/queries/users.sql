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

-- name: SetUserActive :one
-- Status akun dari panel admin (T2.17c). Dipanggil setelah LockUserByID di transaction yang sama,
-- supaya pencabutan refresh token sesudahnya mengikuti urutan lock auth (users -> refresh_tokens).
UPDATE users
SET is_active = $2, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: ListAccounts :many
-- Daftar akun admin (T2.17b): satu halaman akun, terbaru lebih dulu, beserta wallet (role user) atau
-- profil merchant (role merchant); admin tidak punya keduanya, jadi kolomnya NULL lewat LEFT JOIN.
-- password_hash sengaja tidak dipilih. Filter role dan email_pattern NULL berarti tidak dibatasi.
-- email_pattern sudah berupa pola LIKE dari repository, dengan % dan _ milik client di-escape.
-- Keyset sama dengan daftar lain: baris pertama memberi idx_users_created_at batas atas, baris kedua
-- memutus seri created_at lewat id.
SELECT u.id, u.email, u.role, u.is_active, u.created_at, u.updated_at,
    w.id AS wallet_id, w.balance AS wallet_balance,
    m.id AS merchant_id, m.business_name AS merchant_business_name, m.balance AS merchant_balance
FROM users AS u
LEFT JOIN wallets AS w ON w.user_id = u.id
LEFT JOIN merchants AS m ON m.user_id = u.id
WHERE (sqlc.narg('role')::text IS NULL OR u.role = sqlc.narg('role'))
  AND (sqlc.narg('email_pattern')::text IS NULL OR u.email LIKE sqlc.narg('email_pattern') ESCAPE '\')
  AND u.created_at <= COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity')
  AND (u.created_at, u.id) < (
      COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity'),
      COALESCE(sqlc.narg('before_id')::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff')
  )
ORDER BY u.created_at DESC, u.id DESC
LIMIT sqlc.arg('row_limit');
