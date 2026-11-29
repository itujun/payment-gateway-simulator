-- Payment request (invoice) dari merchant, dibayar user dengan saldo wallet (checkout T2.4).
-- Status adalah gerbang checkout: baris ini dikunci lebih dulu (urutan payment_requests → wallets
-- → merchants), dan uang hanya berpindah pada transisi pending → paid, jadi satu invoice tidak
-- bisa dibayar dua kali.
CREATE TABLE payment_requests (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    amount NUMERIC(19,2) NOT NULL CHECK (amount > 0),
    -- NULL berarti tanpa deskripsi; teks kosong tidak disimpan.
    description TEXT CHECK (char_length(description) BETWEEN 1 AND 255),
    -- Dari request create, atau default merchant bila tidak diisi (diputuskan usecase, T2.2).
    -- Disalin ke baris ini, jadi mengganti callback merchant tidak mengubah invoice lama.
    callback_url TEXT NOT NULL CHECK (callback_url <> ''),
    -- Nilainya harus sama dengan domain.PaymentRequestStatus (dijaga integration test repository).
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'paid', 'expired', 'refunded')),
    paid_by_user_id UUID REFERENCES users(id),
    -- Dari masa berlaku pilihan merchant saat create (PRD Bagian 9 poin 3).
    expires_at TIMESTAMPTZ NOT NULL,
    paid_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Masa berlaku selalu positif. Batas 5 menit sampai 7 hari adalah kebijakan, dicek usecase.
    CONSTRAINT chk_payment_requests_expiry CHECK (expires_at > created_at),
    -- Pembayar dan waktu bayar terisi bersamaan, tepat untuk invoice yang pernah dibayar
    -- (refunded selalu pernah paid, karena refund hanya penuh).
    CONSTRAINT chk_payment_requests_paid CHECK (
        (paid_at IS NULL) = (paid_by_user_id IS NULL) AND
        (status IN ('paid', 'refunded')) = (paid_at IS NOT NULL)
    )
);

-- Untuk daftar invoice per merchant, terbaru lebih dulu (dashboard merchant).
CREATE INDEX idx_payment_requests_merchant_id ON payment_requests(merchant_id, created_at DESC);
-- Scanner auto-expire (T2.3) hanya mencari invoice pending yang batas waktunya sudah lewat.
CREATE INDEX idx_payment_requests_expires_at ON payment_requests(expires_at) WHERE status = 'pending';

-- Ditunda sejak 000007, karena tabel payment_requests belum ada. Baris lama berisi NULL.
ALTER TABLE transactions ADD COLUMN payment_request_id UUID REFERENCES payment_requests(id);

-- Baris pembayaran dan refund wajib menunjuk invoice-nya; jenis lain tidak boleh.
ALTER TABLE transactions ADD CONSTRAINT chk_transactions_payment_request CHECK (
    (type IN ('payment_in', 'payment_out', 'refund_in', 'refund_out')) = (payment_request_id IS NOT NULL)
);

-- Paling banyak satu baris per jenis untuk satu invoice: invoice tidak bisa dibayar atau di-refund
-- dua kali, walaupun kode aplikasi salah. Sekaligus index untuk mencari baris ledger per invoice.
CREATE UNIQUE INDEX uq_transactions_payment_request_type
    ON transactions(payment_request_id, type) WHERE payment_request_id IS NOT NULL;
