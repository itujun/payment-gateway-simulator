package domain

import (
	"fmt"
	"math"
	"strings"
)

// Money adalah jumlah uang dalam sen (1 rupiah = 100 sen).
// Integer dipakai karena float tidak bisa menyimpan 0,1 dengan tepat.
// Konversi ke dan dari NUMERIC(19,2) dilakukan di repository.
type Money int64

// MaxMoney adalah nilai Money terbesar: int64 terbesar dalam sen, Rp92.233.720.368.547.758,07.
const MaxMoney Money = math.MaxInt64

// ParseMoney membaca rupiah desimal, mis. "50000", "50000.5", atau "50000.50", menjadi sen.
// Bentuknya kebalikan String: hanya angka, titik sebagai pemisah sen, paling banyak dua desimal.
// Tanda +/-, spasi, pemisah ribuan, notasi ilmiah ("1e3"), dan nilai di atas MaxMoney ditolak
// dengan ErrInvalidMoney. Angka dibaca digit per digit, tanpa float, jadi tidak ada pembulatan.
// Nol diterima: aturan "harus lebih dari nol" milik pemakainya, mis. transfer.
func ParseMoney(s string) (Money, error) {
	rupiah, cents, hasPoint := strings.Cut(s, ".")
	if !isDigits(rupiah) || (hasPoint && (!isDigits(cents) || len(cents) > 2)) {
		return 0, ErrInvalidMoney
	}

	// "5" sen ditulis sebagai "50" supaya semua digit bisa dibaca sebagai satu bilangan sen.
	digits := rupiah + cents + "00"[len(cents):]
	var total int64
	for i := range len(digits) {
		d := int64(digits[i] - '0')
		// total*10 + d tidak boleh melewati int64 terbesar; dicek sebelum dihitung.
		if total > (math.MaxInt64-d)/10 {
			return 0, ErrInvalidMoney
		}
		total = total*10 + d
	}
	return Money(total), nil
}

// isDigits melaporkan apakah s tidak kosong dan hanya berisi angka 0-9.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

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
