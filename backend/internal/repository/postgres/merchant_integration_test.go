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

func TestGetMerchantByUserID(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	users := postgres.NewUserRepository(pool)
	user, created, err := users.CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("toko"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}
	// Merchant lain memastikan pencarian memakai user_id, bukan mengambil baris pertama.
	if _, _, err := users.CreateUserWithMerchant(t.Context(), "lain@example.com", "hash", newMerchant("lain")); err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}
	exec(t, pool, "UPDATE merchants SET callback_url = 'https://toko.example/webhook' WHERE id = $1", created.ID)

	merchant, err := repo.GetMerchantByUserID(t.Context(), user.ID)
	if err != nil {
		t.Fatalf("GetMerchantByUserID: %v", err)
	}
	if merchant.ID != created.ID || merchant.UserID != user.ID {
		t.Errorf("merchant = %+v, want merchant %s of user %s", merchant, created.ID, user.ID)
	}
	if merchant.CallbackURL == nil || *merchant.CallbackURL != "https://toko.example/webhook" {
		t.Errorf("callback url = %v, want https://toko.example/webhook", merchant.CallbackURL)
	}
	assertUTC(t, merchant.CreatedAt, merchant.UpdatedAt)
}

func TestGetMerchantByUserID_Rejected(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	users := postgres.NewUserRepository(pool)
	merchantUser, _, err := users.CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("toko"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}
	walletUser, err := users.CreateUserWithWallet(t.Context(), "budi@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUserWithWallet: %v", err)
	}

	t.Run("user without merchant", func(t *testing.T) {
		for _, userID := range []uuid.UUID{walletUser.ID, uuid.New()} {
			if _, err := repo.GetMerchantByUserID(t.Context(), userID); !errors.Is(err, domain.ErrMerchantNotFound) {
				t.Errorf("user %s: err = %v, want ErrMerchantNotFound", userID, err)
			}
		}
	})

	t.Run("inactive owner", func(t *testing.T) {
		exec(t, pool, "UPDATE users SET is_active = false WHERE id = $1", merchantUser.ID)
		merchant, err := repo.GetMerchantByUserID(t.Context(), merchantUser.ID)
		if !errors.Is(err, domain.ErrUserInactive) {
			t.Errorf("err = %v, want ErrUserInactive", err)
		}
		if merchant != (domain.Merchant{}) {
			t.Errorf("merchant = %+v, want zero value: data akun nonaktif tidak boleh ikut keluar", merchant)
		}
	})
}

// Database yang tidak bisa dihubungi tidak boleh menyamar jadi "merchant tidak ada".
func TestGetMerchantByUserID_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	pool.Close()

	if _, err := repo.GetMerchantByUserID(t.Context(), uuid.New()); err == nil || errors.Is(err, domain.ErrMerchantNotFound) {
		t.Errorf("err = %v, want a database error", err)
	}
}

func TestUpdateMerchantAPIKey(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	user, created, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
		t.Context(), "toko@example.com", "hash", newMerchant("toko"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}
	// Merchant lain memastikan UPDATE hanya mengenai baris milik userID.
	if _, _, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
		t.Context(), "lain@example.com", "hash", newMerchant("lain")); err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}

	if err := repo.UpdateMerchantAPIKey(t.Context(), user.ID, "api-key-hash-baru", "pws_sk_baru"); err != nil {
		t.Fatalf("UpdateMerchantAPIKey: %v", err)
	}

	// Hash lama hilang: key lama langsung ditolak Payment API.
	if _, err := repo.GetMerchantByAPIKeyHash(t.Context(), "api-key-hash-toko"); !errors.Is(err, domain.ErrMerchantNotFound) {
		t.Errorf("old hash: err = %v, want ErrMerchantNotFound", err)
	}
	rotated, err := repo.GetMerchantByAPIKeyHash(t.Context(), "api-key-hash-baru")
	if err != nil {
		t.Fatalf("new hash: %v", err)
	}
	if rotated.ID != created.ID || rotated.APIKeyPrefix != "pws_sk_baru" {
		t.Errorf("merchant = %+v, want merchant %s with prefix pws_sk_baru", rotated, created.ID)
	}
	if !rotated.UpdatedAt.After(created.UpdatedAt) {
		t.Errorf("updated_at = %v, want after %v", rotated.UpdatedAt, created.UpdatedAt)
	}
	if _, err := repo.GetMerchantByAPIKeyHash(t.Context(), "api-key-hash-lain"); err != nil {
		t.Errorf("other merchant: %v, want its key untouched", err)
	}
}

func TestUpdateMerchantAPIKey_Rejected(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	users := postgres.NewUserRepository(pool)
	merchantUser, _, err := users.CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("toko"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}
	walletUser, err := users.CreateUserWithWallet(t.Context(), "budi@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUserWithWallet: %v", err)
	}

	t.Run("user without merchant", func(t *testing.T) {
		for _, userID := range []uuid.UUID{walletUser.ID, uuid.New()} {
			if err := repo.UpdateMerchantAPIKey(t.Context(), userID, "api-key-hash-baru", "pws_sk_baru"); !errors.Is(err, domain.ErrMerchantNotFound) {
				t.Errorf("user %s: err = %v, want ErrMerchantNotFound", userID, err)
			}
		}
	})

	t.Run("inactive owner keeps the old key", func(t *testing.T) {
		exec(t, pool, "UPDATE users SET is_active = false WHERE id = $1", merchantUser.ID)
		if err := repo.UpdateMerchantAPIKey(t.Context(), merchantUser.ID, "api-key-hash-baru", "pws_sk_baru"); !errors.Is(err, domain.ErrUserInactive) {
			t.Errorf("err = %v, want ErrUserInactive", err)
		}
		var hash, prefix string
		err := pool.QueryRow(t.Context(), "SELECT api_key_hash, api_key_prefix FROM merchants WHERE user_id = $1",
			merchantUser.ID).Scan(&hash, &prefix)
		if err != nil {
			t.Fatalf("read merchant: %v", err)
		}
		if hash != "api-key-hash-toko" || prefix != "pws_sk_toko" {
			t.Errorf("hash, prefix = %q, %q, want the old key", hash, prefix)
		}
	})
}

func TestUpdateMerchantAPIKey_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewMerchantRepository(pool)
	pool.Close()

	err := repo.UpdateMerchantAPIKey(t.Context(), uuid.New(), "api-key-hash-baru", "pws_sk_baru")
	if err == nil || errors.Is(err, domain.ErrMerchantNotFound) {
		t.Errorf("err = %v, want a database error", err)
	}
}
