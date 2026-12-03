-- Daftar transaksi admin (T2.17d) membaca seluruh ledger, terbaru lebih dulu, per halaman lewat cursor
-- (created_at, id). Index per pemilik yang sudah ada (wallet_id/merchant_id di depan) tidak bisa
-- dipakai tanpa filter pemilik, jadi tanpa index ini setiap halaman mengurutkan seluruh ledger dulu.
-- id ikut di index supaya urutan pasti walau beberapa baris dibuat pada mikrodetik yang sama.
CREATE INDEX idx_transactions_created_at ON transactions(created_at DESC, id DESC);
