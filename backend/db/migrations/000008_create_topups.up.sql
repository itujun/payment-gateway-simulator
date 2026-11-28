-- Top-up lewat Midtrans Snap. Top-up simulasi tidak memakai tabel ini (hanya ledger).
-- Saldo baru bertambah setelah notifikasi Midtrans terverifikasi (T1.15), pada transisi
-- pending → paid di bawah lock baris ini, jadi notifikasi ganda tidak mengkredit dua kali.
CREATE TABLE topups (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    wallet_id UUID NOT NULL REFERENCES wallets(id),
    -- Dikirim ke Midtrans dan menjadi kunci pencocokan notifikasi. Batas Midtrans: maks. 50 karakter.
    -- Midtrans menerima order_id ganda, jadi keunikannya hanya dijaga UNIQUE ini.
    order_id TEXT NOT NULL UNIQUE CHECK (char_length(order_id) BETWEEN 1 AND 50),
    -- gross_amount IDR di Midtrans wajib bilangan bulat, jadi hanya rupiah utuh.
    amount NUMERIC(19,2) NOT NULL CHECK (amount > 0 AND amount = trunc(amount)),
    -- Nilainya harus sama dengan domain.TopupStatus (dijaga integration test repository).
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'paid', 'failed', 'expired')),
    -- Sesi pembayaran Snap, diisi setelah Snap API sukses (dipanggil di luar transaction).
    snap_token TEXT,
    redirect_url TEXT,
    paid_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Sesi Snap selalu tersimpan utuh: token dan URL pembayaran terisi bersamaan.
    CONSTRAINT chk_topups_payment_session CHECK ((snap_token IS NULL) = (redirect_url IS NULL)),
    -- paid_at terisi tepat saat status paid: tidak ada top-up "paid" tanpa waktu bayar, atau sebaliknya.
    CONSTRAINT chk_topups_paid_at CHECK ((status = 'paid') = (paid_at IS NOT NULL))
);

-- Untuk daftar top-up per wallet, terbaru lebih dulu.
CREATE INDEX idx_topups_wallet_id ON topups(wallet_id, created_at DESC);
