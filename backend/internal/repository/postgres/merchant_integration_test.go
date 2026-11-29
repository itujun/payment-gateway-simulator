//go:build integration

package postgres_test

import (
	"errors"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
)

func TestGetMerchantByAPIKeyHash(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	user, created, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
		t.Context(), "toko@example.com", "hash", newMerchant("toko"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}
	// Merchant lain memastikan pencarian memakai hash, bukan mengambil baris pertama.
	if _, _, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
		t.Context(), "lain@example.com", "hash", newMerchant("lain")); err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}
	exec(t, pool, "UPDATE merchants SET balance = 2500.75 WHERE id = $1", created.ID)

	merchant, err := repo.GetMerchantByAPIKeyHash(t.Context(), "api-key-hash-toko")
	if err != nil {
		t.Fatalf("GetMerchantByAPIKeyHash: %v", err)
	}
	if merchant.ID != created.ID || merchant.UserID != user.ID || merchant.BusinessName != "TokoKopi" {
		t.Errorf("merchant = %+v, want merchant %s of user %s", merchant, created.ID, user.ID)
	}
	if merchant.APIKeyPrefix != "pws_sk_toko" || merchant.Balance != 250_075 {
		t.Errorf("prefix, balance = %q, %d, want pws_sk_toko, 250075 cents", merchant.APIKeyPrefix, merchant.Balance)
	}
	assertUTC(t, merchant.CreatedAt, merchant.UpdatedAt)
}

func TestGetMerchantByAPIKeyHash_Rejected(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	user, _, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
		t.Context(), "toko@example.com", "hash", newMerchant("toko"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}

	t.Run("unknown hash", func(t *testing.T) {
		if _, err := repo.GetMerchantByAPIKeyHash(t.Context(), "api-key-hash-lain"); !errors.Is(err, domain.ErrMerchantNotFound) {
			t.Errorf("err = %v, want ErrMerchantNotFound", err)
		}
	})

	t.Run("inactive owner", func(t *testing.T) {
		exec(t, pool, "UPDATE users SET is_active = false WHERE id = $1", user.ID)
		merchant, err := repo.GetMerchantByAPIKeyHash(t.Context(), "api-key-hash-toko")
		if !errors.Is(err, domain.ErrUserInactive) {
			t.Errorf("err = %v, want ErrUserInactive", err)
		}
		if merchant != (domain.Merchant{}) {
			t.Errorf("merchant = %+v, want zero value: data akun nonaktif tidak boleh ikut keluar", merchant)
		}
	})
}

// Database yang tidak bisa dihubungi tidak boleh menyamar jadi "API key tidak dikenal".
func TestGetMerchantByAPIKeyHash_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	pool.Close()

	if _, err := repo.GetMerchantByAPIKeyHash(t.Context(), "api-key-hash-toko"); err == nil || errors.Is(err, domain.ErrMerchantNotFound) {
		t.Errorf("err = %v, want a database error", err)
	}
}
