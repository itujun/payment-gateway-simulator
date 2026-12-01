-- Outbox webhook PayWaySim → merchant (T2.7). Baris ditulis di transaction yang sama dengan
-- perubahan yang memicunya (checkout, refund nanti): COMMIT bersama, ROLLBACK bersama. Worker
-- membaca tabel ini dan mengirimnya; pengiriman at-least-once.
CREATE TABLE webhook_logs (
    -- Sekaligus ID event yang dikirim ke merchant, supaya merchant bisa membuang kiriman ganda.
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    -- Ketiga jenis event menyangkut satu invoice.
    payment_request_id UUID NOT NULL REFERENCES payment_requests(id),
    -- Nilainya harus sama dengan domain.WebhookEventType (dijaga integration test repository).
    event_type TEXT NOT NULL
        CHECK (event_type IN ('payment.succeeded', 'refund.succeeded', 'refund.failed')),
    -- Bagian data event saja. Amplop (id, type, created_at) disusun worker dari kolom baris ini.
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    -- Disalin dari callback_url invoice saat event dibuat.
    target_url TEXT NOT NULL CHECK (target_url <> ''),
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'delivered', 'retrying', 'failed')),
    attempt_count INT NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    -- Kapan event boleh diambil worker. Event baru langsung jatuh tempo; NULL setelah final.
    next_retry_at TIMESTAMPTZ DEFAULT now(),
    last_attempted_at TIMESTAMPTZ,
    -- Status HTTP dari merchant di percobaan terakhir; NULL bila tidak ada jawaban.
    response_status_code INT,
    last_error TEXT,
    delivered_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Hanya event yang masih menunggu dikirim yang punya jadwal.
    CONSTRAINT chk_webhook_logs_schedule CHECK (
        (status IN ('pending', 'retrying')) = (next_retry_at IS NOT NULL)
    ),
    CONSTRAINT chk_webhook_logs_delivered CHECK ((status = 'delivered') = (delivered_at IS NOT NULL))
);

-- Worker mencari event yang jatuh tempo, paling lama lebih dulu. Event final tidak masuk index.
CREATE INDEX idx_webhook_logs_due ON webhook_logs(next_retry_at) WHERE status IN ('pending', 'retrying');
-- Untuk daftar webhook per merchant, terbaru lebih dulu (dashboard merchant).
CREATE INDEX idx_webhook_logs_merchant_id ON webhook_logs(merchant_id, created_at DESC);
-- Satu invoice paling banyak punya satu event payment.succeeded, walaupun kode aplikasi salah.
-- Event refund tidak dibatasi di sini (refund yang gagal boleh dicoba lagi).
CREATE UNIQUE INDEX uq_webhook_logs_payment_succeeded
    ON webhook_logs(payment_request_id) WHERE event_type = 'payment.succeeded';
