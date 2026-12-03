-- Daftar webhook admin (T2.17e) membaca event seluruh merchant, terbaru lebih dulu, per halaman lewat
-- cursor (created_at, id). Index yang sudah ada diawali kolom lain (next_retry_at, merchant_id,
-- payment_request_id), jadi tanpa index ini setiap halaman mengurutkan seluruh webhook_logs dulu.
-- id ikut di index supaya urutan pasti walau beberapa event dibuat pada mikrodetik yang sama.
CREATE INDEX idx_webhook_logs_created_at ON webhook_logs(created_at DESC, id DESC);
