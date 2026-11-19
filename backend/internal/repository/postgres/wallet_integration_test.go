//go:build integration

package postgres_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
)

func TestGetWalletByUserID(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	user := createUser(t, pool, "budi@example.com")

	// Wallet baru bersaldo nol.
	wallet, err := repo.GetWalletByUserID(t.Context(), user.ID)
	if err != nil {
		t.Fatalf("GetWalletByUserID: %v", err)
	}
	if wallet.UserID != user.ID || wallet.ID == uuid.Nil || wallet.Balance != 0 {
		t.Errorf("wallet = %+v, want empty wallet of user %s", wallet, user.ID)
	}
	assertUTC(t, wallet.CreatedAt, wallet.UpdatedAt)

	// Saldo dengan sen dibaca tepat, tanpa pembulatan.
	if _, err := pool.Exec(t.Context(), "UPDATE wallets SET balance = 150000.50 WHERE user_id = $1", user.ID); err != nil {
		t.Fatalf("set balance: %v", err)
	}
	wallet, err = repo.GetWalletByUserID(t.Context(), user.ID)
	if err != nil || wallet.Balance != 15_000_050 {
		t.Errorf("balance = %d, %v, want 15000050 cents", wallet.Balance, err)
	}
}

func TestGetWalletByUserID_NotFound(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	merchantUser, _, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
		t.Context(), "toko@example.com", "hash", newMerchant("key"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}

	tests := []struct {
		name   string
		userID uuid.UUID
	}{
		{"unknown account", uuid.New()},
		// Merchant menyimpan saldo di tabel merchants, bukan wallets.
		{"merchant account", merchantUser.ID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := repo.GetWalletByUserID(t.Context(), tt.userID); !errors.Is(err, domain.ErrWalletNotFound) {
				t.Errorf("err = %v, want ErrWalletNotFound", err)
			}
		})
	}
}

func TestGetWalletByUserID_InactiveUser(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	user := createUser(t, pool, "budi@example.com")
	if _, err := pool.Exec(t.Context(), "UPDATE users SET is_active = false WHERE id = $1", user.ID); err != nil {
		t.Fatalf("deactivate user: %v", err)
	}

	wallet, err := repo.GetWalletByUserID(t.Context(), user.ID)
	if !errors.Is(err, domain.ErrUserInactive) {
		t.Errorf("err = %v, want ErrUserInactive", err)
	}
	if wallet != (domain.Wallet{}) {
		t.Errorf("wallet = %+v, want zero value: saldo akun nonaktif tidak boleh ikut keluar", wallet)
	}
}

// Database yang tidak bisa dihubungi tidak boleh menyamar jadi "wallet tidak ada".
func TestGetWalletByUserID_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	pool.Close()

	if _, err := repo.GetWalletByUserID(t.Context(), uuid.New()); err == nil || errors.Is(err, domain.ErrWalletNotFound) {
		t.Errorf("err = %v, want a database error", err)
	}
}
