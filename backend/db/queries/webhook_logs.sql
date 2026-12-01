-- name: CreateWebhookLog :exec
-- Outbox: dipanggil di dalam transaction pemicunya, setelah merchant dan invoice dikunci (kunci
-- induk sebelum INSERT anak ber-FK). id, status pending, dan jadwal now() diisi default kolom.
INSERT INTO webhook_logs (merchant_id, payment_request_id, event_type, payload, target_url)
VALUES ($1, $2, $3, $4, $5);
