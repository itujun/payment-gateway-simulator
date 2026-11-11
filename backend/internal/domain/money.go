package domain

// Money adalah jumlah uang dalam sen (1 rupiah = 100 sen).
// Integer dipakai karena float tidak bisa menyimpan 0,1 dengan tepat.
// Konversi ke dan dari NUMERIC(19,2) dilakukan di repository.
type Money int64
