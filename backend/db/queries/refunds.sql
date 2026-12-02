-- name: CreateRefund :one
-- Refund (T2.11): ditulis sekali dengan hasil akhirnya, setelah invoice dan merchant dikunci di
-- transaction yang sama. id dan created_at diisi default kolom.
INSERT INTO refunds (payment_request_id, merchant_id, amount, status, reason, failure_code, reference_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetRefundByReferenceID :one
-- Backstop Idempotency-Key: refund yang sudah tercatat untuk reference ini (paling banyak satu,
-- dijaga UNIQUE reference_id), termasuk refund failed yang tidak punya baris ledger.
SELECT *
FROM refunds
WHERE reference_id = $1;

-- name: ListMerchantRefunds :many
-- Riwayat refund dashboard merchant (T2.16c): satu halaman refund milik satu merchant, succeeded dan
-- failed, terbaru lebih dulu, beserta deskripsi invoice-nya. Keyset sama dengan daftar invoice: baris
-- pertama memberi index idx_refunds_merchant_id batas atas, baris kedua memutus seri created_at lewat id.
-- Invoice dibaca lewat primary key, sekali per refund di halaman ini.
SELECT sqlc.embed(r), p.description AS payment_description
FROM refunds AS r
JOIN payment_requests AS p ON p.id = r.payment_request_id
WHERE r.merchant_id = sqlc.arg('merchant_id')
  AND r.created_at <= COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity')
  AND (r.created_at, r.id) < (
      COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity'),
      COALESCE(sqlc.narg('before_id')::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff')
  )
ORDER BY r.created_at DESC, r.id DESC
LIMIT sqlc.arg('row_limit');
