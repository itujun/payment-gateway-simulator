-- FK, CHECK, dan index unik kolom ini ikut terhapus bersama kolomnya.
ALTER TABLE transactions DROP COLUMN payment_request_id;
-- Index ikut terhapus bersama tabelnya.
DROP TABLE payment_requests;
