package domain

import (
	"errors"
	"testing"
)

// Wallet dan merchant berbagi aturan Debit, jadi tabel yang sama dijalankan untuk keduanya.
func TestDebit(t *testing.T) {
	tests := []struct {
		name        string
		balance     Money
		amount      Money
		wantErr     error
		wantBalance Money
	}{
		{"partial balance", 10_000, 2_550, nil, 7_450},
		{"whole balance", 10_000, 10_000, nil, 0},
		{"one cent short", 10_000, 10_001, ErrInsufficientBalance, 10_000},
		{"empty wallet", 0, 1, ErrInsufficientBalance, 0},
		{"zero amount", 10_000, 0, ErrInvalidAmount, 10_000},
		{"negative amount", 10_000, -500, ErrInvalidAmount, 10_000},
	}
	for _, tt := range tests {
		t.Run("wallet/"+tt.name, func(t *testing.T) {
			w := Wallet{Balance: tt.balance}
			if err := w.Debit(tt.amount); !errors.Is(err, tt.wantErr) {
				t.Errorf("Debit(%d) err = %v, want %v", tt.amount, err, tt.wantErr)
			}
			if w.Balance != tt.wantBalance {
				t.Errorf("balance = %d, want %d", w.Balance, tt.wantBalance)
			}
		})
		t.Run("merchant/"+tt.name, func(t *testing.T) {
			m := Merchant{Balance: tt.balance}
			if err := m.Debit(tt.amount); !errors.Is(err, tt.wantErr) {
				t.Errorf("Debit(%d) err = %v, want %v", tt.amount, err, tt.wantErr)
			}
			if m.Balance != tt.wantBalance {
				t.Errorf("balance = %d, want %d", m.Balance, tt.wantBalance)
			}
		})
	}
}

// Wallet dan merchant berbagi aturan Credit, jadi tabel yang sama dijalankan untuk keduanya.
func TestCredit(t *testing.T) {
	tests := []struct {
		name        string
		balance     Money
		amount      Money
		wantErr     error
		wantBalance Money
	}{
		{"empty wallet", 0, 2_550, nil, 2_550},
		{"up to the limit", MaxMoney - 100, 100, nil, MaxMoney},
		{"one cent over the limit", MaxMoney - 100, 101, ErrBalanceLimitExceeded, MaxMoney - 100},
		{"full wallet", MaxMoney, 1, ErrBalanceLimitExceeded, MaxMoney},
		{"zero amount", 10_000, 0, ErrInvalidAmount, 10_000},
		{"negative amount", 10_000, -500, ErrInvalidAmount, 10_000},
	}
	for _, tt := range tests {
		t.Run("wallet/"+tt.name, func(t *testing.T) {
			w := Wallet{Balance: tt.balance}
			if err := w.Credit(tt.amount); !errors.Is(err, tt.wantErr) {
				t.Errorf("Credit(%d) err = %v, want %v", tt.amount, err, tt.wantErr)
			}
			if w.Balance != tt.wantBalance {
				t.Errorf("balance = %d, want %d", w.Balance, tt.wantBalance)
			}
		})
		t.Run("merchant/"+tt.name, func(t *testing.T) {
			m := Merchant{Balance: tt.balance}
			if err := m.Credit(tt.amount); !errors.Is(err, tt.wantErr) {
				t.Errorf("Credit(%d) err = %v, want %v", tt.amount, err, tt.wantErr)
			}
			if m.Balance != tt.wantBalance {
				t.Errorf("balance = %d, want %d", m.Balance, tt.wantBalance)
			}
		})
	}
}
