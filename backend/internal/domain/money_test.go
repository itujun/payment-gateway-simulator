package domain

import (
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
