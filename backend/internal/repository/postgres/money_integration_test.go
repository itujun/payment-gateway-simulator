//go:build integration

package postgres

import (
	"errors"
	"math"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgtype"
)

// Konversi diuji lewat PostgreSQL asli: nilai dikirim sebagai parameter, disimpan sebagai
// NUMERIC(19,2), lalu dibaca kembali dalam bentuk yang dikembalikan pgx.
func TestMoneyNumeric_PostgreSQL(t *testing.T) {
	pool := testdb.New(t)

	tests := []struct {
		money domain.Money
		text  string
	}{
		{0, "0.00"},
		{1, "0.01"},
		{1050, "10.50"},
		{100_000_000, "1000000.00"},
		// Int64 terbesar masih muat di NUMERIC(19,2), jadi arah Money → NUMERIC tidak bisa overflow.
		{math.MaxInt64, "92233720368547758.07"},
	}
	for _, tt := range tests {
		var text string
		var back pgtype.Numeric
		err := pool.QueryRow(t.Context(), "SELECT $1::numeric(19,2)::text, $1::numeric(19,2)",
			numericFromMoney(tt.money)).Scan(&text, &back)
		if err != nil {
			t.Fatalf("query %d: %v", tt.money, err)
		}
		if text != tt.text {
			t.Errorf("%d stored as %q, want %q", tt.money, text, tt.text)
		}
		if got, err := moneyFromNumeric(back); err != nil || got != tt.money {
			t.Errorf("%d read back as %d, %v", tt.money, got, err)
		}
	}
}

// Arah sebaliknya bisa overflow: NUMERIC(19,2) menampung nilai yang lebih besar dari int64 sen.
func TestMoneyFromNumeric_PostgreSQLOverflow(t *testing.T) {
	pool := testdb.New(t)

	var n pgtype.Numeric
	if err := pool.QueryRow(t.Context(), "SELECT 99999999999999999.99::numeric(19,2)").Scan(&n); err != nil {
		t.Fatalf("query: %v", err)
	}
	if _, err := moneyFromNumeric(n); !errors.Is(err, errMoneyOverflow) {
		t.Errorf("err = %v, want errMoneyOverflow", err)
	}
}
