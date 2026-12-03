-- name: CreateWebhookLog :exec
-- Outbox: dipanggil di dalam transaction pemicunya, setelah merchant dan invoice dikunci (kunci
-- induk sebelum INSERT anak ber-FK). id, status pending, dan jadwal now() diisi default kolom.
INSERT INTO webhook_logs (merchant_id, payment_request_id, event_type, payload, target_url)
VALUES ($1, $2, $3, $4, $5);

-- name: ClaimDueWebhooks :many
-- Worker mengklaim satu batch event yang jatuh tempo, paling lama dulu, dalam satu statement:
--   - SKIP LOCKED melewati baris yang sedang dikunci worker lain, jadi dua worker tidak pernah
--     mengklaim event yang sama dan tidak saling menunggu. Event dari checkout yang belum COMMIT
--     memang tidak terlihat.
--   - next_retry_at dimajukan ke lease_until (lease): event tidak jatuh tempo lagi selama sedang
--     dikirim. Bila worker mati di tengah jalan, event jatuh tempo lagi setelah lease habis dan
--     dikirim ulang (at-least-once).
--   - attempt_count naik saat klaim dan menjadi token percobaan ini untuk SaveWebhookResult.
-- Secret webhook merchant ikut dibaca lewat FROM merchants (hanya dibaca, tidak dikunci).
UPDATE webhook_logs AS w
SET attempt_count = w.attempt_count + 1,
    last_attempted_at = @now::timestamptz,
    next_retry_at = @lease_until::timestamptz,
    updated_at = now()
FROM merchants AS m
WHERE m.id = w.merchant_id AND w.id IN (
    SELECT due.id FROM webhook_logs AS due
    WHERE due.status IN ('pending', 'retrying') AND due.next_retry_at <= @now::timestamptz
    ORDER BY due.next_retry_at
    LIMIT @batch_size
    FOR NO KEY UPDATE SKIP LOCKED
)
RETURNING w.id, w.merchant_id, w.payment_request_id, w.event_type, w.payload, w.target_url,
    w.attempt_count, w.created_at, m.webhook_secret_encrypted;

-- name: SaveWebhookResult :execrows
-- Hasil satu percobaan. Hanya disimpan bila attempt_count masih sama dengan saat diklaim: worker
-- yang terlalu lama (lease-nya habis lalu event diklaim ulang) tidak menimpa hasil percobaan yang
-- lebih baru. 0 baris berarti lease sudah berpindah.
UPDATE webhook_logs
SET status = @status, next_retry_at = @next_retry_at, delivered_at = @delivered_at,
    response_status_code = @response_status_code, last_error = @last_error, updated_at = now()
WHERE id = @id AND attempt_count = @attempt_count;

-- name: ListAdminWebhooks :many
-- Daftar webhook admin (T2.17e): satu halaman event seluruh merchant, terbaru lebih dulu, beserta nama
-- usaha merchant tujuan. payload sengaja tidak dibaca: isinya bisa besar dan tidak dibutuhkan untuk
-- memantau pengiriman (status, percobaan, dan error terakhir sudah cukup). Filter NULL berarti tidak
-- dibatasi. Keyset memakai pola COALESCE yang sama dengan daftar admin lain, supaya
-- idx_webhook_logs_created_at tetap dipakai untuk melompat.
SELECT w.id, w.merchant_id, w.payment_request_id, w.event_type, w.target_url, w.status,
       w.attempt_count, w.next_retry_at, w.last_attempted_at, w.response_status_code, w.last_error,
       w.delivered_at, w.created_at, m.business_name AS merchant_name
FROM webhook_logs AS w
JOIN merchants AS m ON m.id = w.merchant_id
WHERE (sqlc.narg('status')::text IS NULL OR w.status = sqlc.narg('status'))
  AND (sqlc.narg('merchant_id')::uuid IS NULL OR w.merchant_id = sqlc.narg('merchant_id'))
  AND w.created_at <= COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity')
  AND (w.created_at, w.id) < (
      COALESCE(sqlc.narg('before_created_at')::timestamptz, 'infinity'),
      COALESCE(sqlc.narg('before_id')::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff')
  )
ORDER BY w.created_at DESC, w.id DESC
LIMIT sqlc.arg('row_limit');

-- name: RetryFailedWebhook :one
-- Kirim ulang manual dari panel admin (T2.17e): event failed dijadwalkan ulang sekarang, lalu worker
-- yang mengirimnya (lease, tanda tangan, perlindungan SSRF), bukan request admin. Satu statement
-- bersyarat: dua admin yang menekan bersamaan antre di lock baris, yang kedua membaca ulang status
-- (sudah retrying) dan mendapat 0 baris. Event failed tidak pernah dipegang worker, jadi tidak ada
-- pengiriman yang sedang berjalan untuknya.
-- attempt_count sengaja dipertahankan: nilainya token lease SaveWebhookResult, dan mengembalikannya ke
-- angka lama bisa membuat hasil worker yang sudah basi diterima lagi. Akibatnya kirim ulang = satu
-- percobaan tambahan; gagal lagi langsung failed tanpa backoff.
-- Jadwal memakai now() database, sama dengan event baru (DEFAULT now()).
-- Kolom yang dikembalikan sama urutannya dengan ListAdminWebhooks, supaya baris hasilnya bisa
-- dikonversi ke tipe yang sama.
UPDATE webhook_logs AS w
SET status = 'retrying', next_retry_at = now(), updated_at = now()
FROM merchants AS m
WHERE m.id = w.merchant_id AND w.id = @id AND w.status = 'failed'
RETURNING w.id, w.merchant_id, w.payment_request_id, w.event_type, w.target_url, w.status,
    w.attempt_count, w.next_retry_at, w.last_attempted_at, w.response_status_code, w.last_error,
    w.delivered_at, w.created_at, m.business_name AS merchant_name;

-- name: GetWebhookStatus :one
-- Dipanggil hanya bila RetryFailedWebhook tidak mengubah baris, untuk membedakan event yang tidak
-- ada (404) dari event yang statusnya bukan failed (409).
SELECT status FROM webhook_logs WHERE id = $1;
