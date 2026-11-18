package postgres

import (
	"errors"
	"math"
	"math/big"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestMoneyNumericRoundTrip(t *testing.T) {
	for _, m := range []domain.Money{0, 1, 1050, -1050, math.MaxInt64, math.MinInt64} {
		got, err := moneyFromNumeric(numericFromMoney(m))
		if err != nil || got != m {
			t.Errorf("round trip %d = %d, %v", m, got, err)
		}
	}
}

func TestMoneyFromNumeric(t *testing.T) {
	// num membuat NUMERIC bernilai i × 10^exp, sama dengan bentuk yang dikembalikan pgx.
	num := func(i string, exp int32) pgtype.Numeric {
		n, ok := new(big.Int).SetString(i, 10)
		if !ok {
			t.Fatalf("bad test number %q", i)
		}
		return pgtype.Numeric{Int: n, Exp: exp, Valid: true}
	}

	tests := []struct {
		name    string
		in      pgtype.Numeric
		want    domain.Money
		wantErr error
	}{
		{name: "two decimals", in: num("1050", -2), want: 1050},
		{name: "one decimal", in: num("105", -1), want: 1050},
		{name: "trailing zero decimals", in: num("10500", -3), want: 1050},
		{name: "positive exponent", in: num("15", 3), want: 1_500_000},
		{name: "negative", in: num("-1050", -2), want: -1050},
		{name: "zero with any exponent", in: num("0", 40), want: 0},
		{name: "largest int64", in: num("9223372036854775807", -2), want: math.MaxInt64},
		{name: "10^18 cents", in: num("1", 16), want: 1_000_000_000_000_000_000},

		{name: "fraction of a cent", in: num("10501", -3), wantErr: errMoneyFraction},
		{name: "above int64", in: num("9223372036854775808", -2), wantErr: errMoneyOverflow},
		{name: "below int64", in: num("-9223372036854775809", -2), wantErr: errMoneyOverflow},
		{name: "10^19 cents", in: num("10", 16), wantErr: errMoneyOverflow},
		{name: "huge exponent", in: num("1", 1_000_000), wantErr: errMoneyOverflow},
		{name: "null", in: pgtype.Numeric{}, wantErr: errMoneyNotFinite},
		{name: "nan", in: pgtype.Numeric{NaN: true, Valid: true}, wantErr: errMoneyNotFinite},
		{name: "infinity", in: pgtype.Numeric{InfinityModifier: pgtype.Infinity, Valid: true}, wantErr: errMoneyNotFinite},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := moneyFromNumeric(tt.in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}
