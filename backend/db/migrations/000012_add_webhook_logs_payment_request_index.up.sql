-- Daftar invoice dashboard merchant (T2.16b) menampilkan event webhook terbaru setiap invoice. Tanpa
-- index ini, mencari event satu invoice membaca seluruh webhook_logs, sekali untuk setiap baris daftar.
-- id ikut di index supaya urutan "terbaru" pasti walau dua event punya created_at yang sama.
CREATE INDEX idx_webhook_logs_payment_request ON webhook_logs(payment_request_id, created_at DESC, id DESC);
