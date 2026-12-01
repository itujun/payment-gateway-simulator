-- Refund penuh atas invoice paid, diajukan merchant (T2.9 sampai T2.11). Refund diproses sinkron
-- dalam satu transaction bersama perpindahan uangnya, jadi baris ditulis sekali dengan hasil
-- akhirnya (succeeded atau failed) dan tidak ada status pending. Permintaan yang ditolak sebelum
-- dicoba (invoice bukan milik merchant, belum dibayar, sudah di-refund) tidak dicatat di sini.
CREATE TABLE refunds (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    payment_request_id UUID NOT NULL REFERENCES payment_requests(id),
    -- Disalin dari invoice, untuk daftar refund per merchant tanpa join.
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    -- Selalu sama dengan amount invoice (refund penuh); disalin repository saat menulis.
    amount NUMERIC(19,2) NOT NULL CHECK (amount > 0),
    -- Nilainya harus sama dengan domain.RefundStatus (dijaga integration test repository).
    status TEXT NOT NULL CHECK (status IN ('succeeded', 'failed')),
    -- NULL berarti merchant tidak mengisi alasan; teks kosong tidak disimpan.
    reason TEXT CHECK (char_length(reason) BETWEEN 1 AND 255),
    -- Nilainya harus sama dengan domain.RefundFailureCode (dijaga integration test repository).
    failure_code TEXT CHECK (failure_code IN ('insufficient_merchant_balance', 'wallet_balance_limit')),
    -- Dibuat dari Idempotency-Key, sama dengan reference_id baris ledger refund. Retry dengan key
    -- yang sama menemukan refund ini walaupun catatan di Redis sudah hilang, termasuk refund failed
    -- yang tidak punya baris ledger.
    reference_id UUID NOT NULL UNIQUE,
    -- Sekaligus waktu refund diproses, karena baris ditulis bersama hasilnya.
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Kode kegagalan terisi tepat untuk refund failed.
    CONSTRAINT chk_refunds_failure CHECK ((status = 'failed') = (failure_code IS NOT NULL))
);

-- Paling banyak satu refund succeeded per invoice, walaupun kode aplikasi salah. Refund failed
-- boleh berulang: merchant boleh mencoba lagi setelah saldonya cukup.
CREATE UNIQUE INDEX uq_refunds_succeeded ON refunds(payment_request_id) WHERE status = 'succeeded';
-- Untuk riwayat refund per merchant, terbaru lebih dulu (dashboard merchant).
CREATE INDEX idx_refunds_merchant_id ON refunds(merchant_id, created_at DESC);
-- Untuk mencari semua refund (termasuk yang failed) milik satu invoice.
CREATE INDEX idx_refunds_payment_request_id ON refunds(payment_request_id);
