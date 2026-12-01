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
