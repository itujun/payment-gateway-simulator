-- Ledger: setiap perubahan saldo dicatat sebagai baris baru beserta snapshot saldonya.
-- Kolom payment_request_id menyusul di Fase 2, bersama tabel payment_requests.
CREATE TABLE transactions (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    wallet_id UUID REFERENCES wallets(id),
    merchant_id UUID REFERENCES merchants(id),
    type TEXT NOT NULL CHECK (type IN (
        'topup', 'topup_simulated', 'transfer_in', 'transfer_out',
        'payment_in', 'payment_out', 'refund_in', 'refund_out'
    )),
    -- Selalu positif; arah pergerakan ditentukan type.
    amount NUMERIC(19,2) NOT NULL CHECK (amount > 0),
    -- Saldo tidak pernah negatif (CHECK di wallets dan merchants), begitu juga snapshot-nya.
    balance_after NUMERIC(19,2) NOT NULL CHECK (balance_after >= 0),
    reference_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Tepat satu pemilik per baris: wallet user atau merchant.
    CONSTRAINT chk_exactly_one_owner CHECK (
        (wallet_id IS NOT NULL AND merchant_id IS NULL) OR
        (wallet_id IS NULL AND merchant_id IS NOT NULL)
    ),
    -- Satu event tidak bisa tercatat dua kali dengan jenis yang sama (backstop idempotency).
    CONSTRAINT uq_transactions_reference_type UNIQUE (reference_id, type)
);

-- Untuk riwayat transaksi per pemilik, terbaru lebih dulu.
CREATE INDEX idx_transactions_wallet_id ON transactions(wallet_id, created_at DESC);
CREATE INDEX idx_transactions_merchant_id ON transactions(merchant_id, created_at DESC);

-- Ledger hanya boleh ditambah. Koreksi dicatat sebagai baris baru, bukan dengan mengubah baris lama.
CREATE FUNCTION reject_transactions_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'transactions is append-only: % is not allowed', TG_OP;
END;
$$;

-- Level statement supaya TRUNCATE ikut ditolak (trigger per baris tidak berlaku untuk TRUNCATE).
CREATE TRIGGER trg_transactions_append_only
    BEFORE UPDATE OR DELETE OR TRUNCATE ON transactions
    FOR EACH STATEMENT EXECUTE FUNCTION reject_transactions_change();
