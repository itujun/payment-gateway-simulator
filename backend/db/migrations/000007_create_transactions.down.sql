-- Index dan trigger ikut terhapus bersama tabelnya; fungsinya dihapus terpisah.
DROP TABLE transactions;
DROP FUNCTION reject_transactions_change();
