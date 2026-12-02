-- Daftar akun admin (T2.17b) diurutkan dari akun terbaru dan dibaca per halaman lewat cursor
-- (created_at, id). Tanpa index ini, setiap halaman mengurutkan seluruh tabel users dulu.
-- id ikut di index supaya urutan pasti walau dua akun dibuat pada mikrodetik yang sama.
CREATE INDEX idx_users_created_at ON users(created_at DESC, id DESC);
