package domain

import (
	"errors"
	"math"
	"testing"
)

func TestMoneyString(t *testing.T) {
	tests := []struct {
		money Money
		want  string
	}{
		{0, "0.00"},
		{5, "0.05"},
		{50, "0.50"},
		{1050, "10.50"},
		{15_000_000, "150000.00"},
		{-1050, "-10.50"},
		{-5, "-0.05"},
		{math.MaxInt64, "92233720368547758.07"},
		// -MinInt64 tidak muat di int64; tanda dan angkanya tetap harus benar.
		{math.MinInt64, "-92233720368547758.08"},
	}

	for _, tt := range tests {
		if got := tt.money.String(); got != tt.want {
			t.Errorf("Money(%d).String() = %q, want %q", int64(tt.money), got, tt.want)
		}
	}
}

func TestParseMoney(t *testing.T) {
	tests := []struct {
		input string
		want  Money
	}{
		{"0", 0},
		{"0.00", 0},
		{"1", 100},
		{"0.05", 5},
		{"0.5", 50},
		{"10.50", 1050},
		{"150000", 15_000_000},
		{"150000.00", 15_000_000},
		{"007.10", 710},
		{"92233720368547758.07", math.MaxInt64},
	}
	for _, tt := range tests {
		got, err := ParseMoney(tt.input)
		if err != nil || got != tt.want {
			t.Errorf("ParseMoney(%q) = %d, %v; want %d, nil", tt.input, int64(got), err, int64(tt.want))
		}
	}
}

func TestParseMoney_Invalid(t *testing.T) {
	inputs := []string{
		"",
		" ",
		".",
		"-1",
		"+1",
		"-0.01",
		"1.234", // pecahan sen
		"1.",    // titik tanpa sen
		".50",   // sen tanpa rupiah
		"1.2.3", // dua titik
		"1,50",  // koma bukan pemisah sen
		"1.000.000",
		"1 000",
		" 1",
		"1 ",
		"1e3",
		"0x10",
		"１２", // angka full-width bukan 0-9
		"NaN",
		"Infinity",
		"92233720368547758.08", // satu sen di atas MaxMoney
		"100000000000000000000",
	}
	for _, input := range inputs {
		if got, err := ParseMoney(input); !errors.Is(err, ErrInvalidMoney) || got != 0 {
			t.Errorf("ParseMoney(%q) = %d, %v; want 0, ErrInvalidMoney", input, int64(got), err)
		}
	}
}

// ParseMoney adalah kebalikan String untuk semua nilai yang tidak negatif.
func TestParseMoney_RoundTrip(t *testing.T) {
	for _, m := range []Money{0, 1, 99, 100, 1050, 15_000_050, MaxMoney} {
		if got, err := ParseMoney(m.String()); err != nil || got != m {
			t.Errorf("ParseMoney(%q) = %d, %v; want %d", m.String(), int64(got), err, int64(m))
		}
	}
}
