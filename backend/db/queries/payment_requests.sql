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

-- name: LockPaymentRequestByID :one
-- Checkout (T2.4): mengunci baris invoice sampai transaction selesai. Lock pertama di jalur
-- invoice (payment_requests → wallets → merchants), jadi dua checkout untuk invoice yang sama
-- antre di sini, dan yang kedua membaca status yang sudah ditulis yang pertama.
SELECT *
FROM payment_requests
WHERE id = $1
FOR NO KEY UPDATE;

-- name: MarkPaymentRequestPaid :one
-- Hanya dipanggil setelah LockPaymentRequestByID di transaction yang sama. Syarat status pending
-- adalah penjaga kedua; tanpa baris yang berubah, pgx mengembalikan ErrNoRows. Cast ::uuid membuat
-- parameternya uuid.UUID (pembayar selalu ada), bukan *uuid.UUID dari kolom yang nullable.
UPDATE payment_requests
SET status = 'paid', paid_by_user_id = @paid_by_user_id::uuid, paid_at = now(), updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: MarkPaymentRequestRefunded :one
-- Refund (T2.11): hanya dipanggil setelah LockPaymentRequestByID di transaction yang sama. Syarat
-- status paid adalah penjaga kedua; tanpa baris yang berubah, pgx mengembalikan ErrNoRows.
-- Pembayar dan paid_at tetap terisi (chk_payment_requests_paid).
UPDATE payment_requests
SET status = 'refunded', updated_at = now()
WHERE id = @id AND status = 'paid'
RETURNING *;

-- name: ListMerchantPaymentRequests :many
-- Satu halaman invoice milik satu merchant, terbaru lebih dulu, beserta event webhook terbaru
-- masing-masing (NULL bila belum ada, mis. invoice yang belum dibayar). Keyset sama dengan riwayat
-- wallet: baris pertama memberi index idx_payment_requests_merchant_id batas atas, baris kedua
-- memutus seri created_at yang sama lewat id.
-- Event terbaru dipilih subquery yang hanya membaca id lewat idx_webhook_logs_payment_request, sekali
-- per invoice di halaman ini, lalu baris lengkapnya diambil lewat primary key. Ditulis sebagai LEFT JOIN
-- ke tabel (bukan LEFT JOIN LATERAL) supaya sqlc tahu kolom webhook bisa NULL.
SELECT sqlc.embed(p),
       w.event_type AS webhook_event_type,
       w.status AS webhook_status,
       w.attempt_count AS webhook_attempt_count
FROM payment_requests AS p
LEFT JOIN webhook_logs AS w ON w.id = (
    SELECT wl.id
    FROM webhook_logs AS wl
    WHERE wl.payment_request_id = p.id
    ORDER BY wl.created_at DESC, wl.id DESC
    LIMIT 1
)
WHERE p.merchant_id = sqlc.arg('merchant_id')
  AND p.created_at <= COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity')
  AND (p.created_at, p.id) < (
      COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity'),
      COALESCE(sqlc.narg('before_id')::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff')
  )
ORDER BY p.created_at DESC, p.id DESC
LIMIT sqlc.arg('row_limit');
