-- name: CreatePaymentRequest :one
-- expires_at dihitung dari now() yang sama dengan created_at (seperti topups), jadi masa berlaku
-- tepat expires_in_seconds walaupun jam server aplikasi dan jam database berbeda sedikit.
INSERT INTO payment_requests (merchant_id, amount, description, callback_url, expires_at)
VALUES (
    @merchant_id,
    @amount,
    @description,
    @callback_url,
    now() + make_interval(secs => @expires_in_seconds::bigint)
)
RETURNING *;

-- name: ExpireDuePaymentRequests :execrows
-- Scanner auto-expire (T2.3): satu batch invoice pending yang batas bayarnya sudah lewat
-- (expires_at <= @now, sama dengan IsExpired), paling lama dulu. SKIP LOCKED melewati invoice
-- yang sedang dikunci checkout, jadi scanner tidak pernah menahan pembayaran; putaran berikutnya
-- menanganinya bila checkout batal. Baris yang dikunci subquery dibaca ulang dalam versi terbaru,
-- jadi invoice yang baru saja paid tidak ikut; status = 'pending' di luar subquery penjaga kedua.
UPDATE payment_requests
SET status = 'expired', updated_at = now()
WHERE status = 'pending' AND id IN (
    SELECT due.id FROM payment_requests AS due
    WHERE due.status = 'pending' AND due.expires_at <= @now
    ORDER BY due.expires_at
    LIMIT @batch_size
    FOR NO KEY UPDATE SKIP LOCKED
);

-- name: GetPaymentRequestForCheckout :one
-- Halaman bayar (T2.14): invoice beserta nama bisnis merchant-nya dalam satu query. Tanpa lock:
-- hanya untuk ditampilkan, checkout (T2.4) membaca dan mengunci barisnya lagi sebelum uang pindah.
SELECT sqlc.embed(p), m.business_name
FROM payment_requests AS p
JOIN merchants AS m ON m.id = p.merchant_id
WHERE p.id = $1;
