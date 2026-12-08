-- name: CreateTopup :one
-- order_id = id baris ini (UUIDv7, 36 karakter). uuidv7() dipanggil sekali di subquery supaya
-- kedua kolom berisi nilai yang sama. created_at dari database dipakai juga sebagai awal masa
-- berlaku sesi Snap, jadi keduanya selalu cocok.
INSERT INTO topups (id, wallet_id, order_id, amount)
SELECT new_topup.id, @wallet_id::uuid, new_topup.id::text, @amount::numeric
FROM (SELECT uuidv7() AS id) AS new_topup
RETURNING *;

-- name: AttachTopupPaymentSession :execrows
-- Bersyarat status = 'pending' dalam satu statement, jadi aman terhadap notifikasi yang mengubah
-- status bersamaan tanpa lock eksplisit. 0 baris = top-up tidak ada atau sudah bukan pending.
UPDATE topups
SET snap_token = @snap_token::text, redirect_url = @redirect_url::text, updated_at = now()
WHERE id = @id AND status = 'pending';

-- name: MarkTopupFailed :execrows
-- Dipanggil bila Snap API gagal, atau Midtrans menyatakan pembayaran ditolak, dibatalkan, atau
-- gagal. Status final (paid, expired) tidak pernah ditimpa.
UPDATE topups
SET status = 'failed', updated_at = now()
WHERE id = $1 AND status = 'pending';

-- name: MarkTopupExpired :execrows
-- Dipanggil bila Midtrans menyatakan batas bayar lewat. Sama dengan MarkTopupFailed: hanya dari
-- pending, jadi dua notifikasi bersamaan tidak bisa saling menimpa tanpa lock eksplisit.
UPDATE topups
SET status = 'expired', updated_at = now()
WHERE id = $1 AND status = 'pending';

-- name: GetTopupByOrderID :one
-- Mencari top-up dari notifikasi Midtrans. Tanpa lock: notifikasi hanya membaca, lalu mengubah
-- status lewat UPDATE bersyarat di atas, atau lewat CreditTopup yang mengunci baris (LockTopupByID).
SELECT * FROM topups WHERE order_id = $1;

-- name: GetUserTopup :one
-- Status top-up untuk pemiliknya (halaman status frontend). Kepemilikan dicek di query yang sama:
-- top-up milik user lain tidak pernah terbaca, jadi hasilnya sama dengan top-up yang tidak ada.
SELECT t.*
FROM topups t
JOIN wallets w ON w.id = t.wallet_id
WHERE t.id = sqlc.arg(id) AND w.user_id = sqlc.arg(user_id);

-- name: LockTopupByID :one
-- Mengunci baris top-up sampai transaction kredit selesai. Inilah penjaga kredit ganda: notifikasi
-- paid yang datang bersamaan antre di sini, dan yang kedua melihat status sudah bukan pending.
SELECT * FROM topups WHERE id = $1 FOR NO KEY UPDATE;

-- name: MarkTopupPaid :exec
-- Hanya dipanggil di transaction kredit, setelah LockTopupByID melihat status pending.
UPDATE topups
SET status = 'paid', paid_at = now(), updated_at = now()
WHERE id = $1;
