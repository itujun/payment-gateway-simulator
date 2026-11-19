package domain

import "fmt"

// Money adalah jumlah uang dalam sen (1 rupiah = 100 sen).
// Integer dipakai karena float tidak bisa menyimpan 0,1 dengan tepat.
// Konversi ke dan dari NUMERIC(19,2) dilakukan di repository.
type Money int64

// String menulis Money sebagai rupiah dengan tepat dua desimal, mis. 1050 sen → "10.50".
// Bentuknya sama dengan kolom NUMERIC(19,2), dan dipakai untuk uang di JSON: string, bukan
// angka, supaya JavaScript tidak membulatkannya diam-diam.
func (m Money) String() string {
	// Bagi dulu, baru buang tanda minusnya. Membalik tanda m lebih dulu akan meluap untuk
	// int64 terkecil, karena lawannya tidak muat di int64; hasil bagi 100 selalu muat.
	rupiah, cents := int64(m)/100, int64(m)%100
	sign := ""
	if m < 0 {
		sign = "-"
		rupiah, cents = -rupiah, -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, rupiah, cents)
}
