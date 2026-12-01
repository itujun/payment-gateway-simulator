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
