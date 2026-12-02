//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
)

func TestSetAccountActive(t *testing.T) {
	pool := testdb.New(t)
	users := postgres.NewUserRepository(pool)
	tokens := postgres.NewRefreshTokenRepository(pool)
	budi := createUser(t, pool, "budi@example.com")
	sari := createUser(t, pool, "sari@example.com")
	issue(t, tokens, budi.ID, "budi-laptop", time.Hour)
	issue(t, tokens, budi.ID, "budi-phone", time.Hour)
	issue(t, tokens, sari.ID, "sari-phone", time.Hour)
	// updated_at dimundurkan supaya terlihat diperbarui oleh perubahan status.
	exec(t, pool, "UPDATE users SET updated_at = $2 WHERE id = $1", budi.ID, listBase)

	// Menonaktifkan: status tersimpan dan semua sesi Budi dicabut, sesi Sari tidak tersentuh.
	off, err := users.SetAccountActive(t.Context(), budi.ID, false)
	if err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if off.ID != budi.ID || off.Email != "budi@example.com" || off.Role != domain.RoleUser || off.IsActive {
		t.Errorf("deactivated = %+v, want budi inactive", off)
	}
	if !off.UpdatedAt.After(listBase) {
		t.Errorf("updated_at = %v, want it moved past %v", off.UpdatedAt, listBase)
	}
	assertUTC(t, off.CreatedAt, off.UpdatedAt)
	if queryBool(t, pool, "SELECT is_active FROM users WHERE id = $1", budi.ID) {
		t.Error("users.is_active is still true")
	}
	assertTokens(t, pool, map[string]tokenState{"budi-laptop": tokenRevoked, "budi-phone": tokenRevoked, "sari-phone": tokenActive})

	// Menonaktifkan lagi tetap berhasil (idempoten).
	if _, err := users.SetAccountActive(t.Context(), budi.ID, false); err != nil {
		t.Fatalf("deactivate again: %v", err)
	}

	// Mengaktifkan lagi tidak menghidupkan sesi lama: Budi harus login ulang.
	on, err := users.SetAccountActive(t.Context(), budi.ID, true)
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	if !on.IsActive || !queryBool(t, pool, "SELECT is_active FROM users WHERE id = $1", budi.ID) {
		t.Errorf("activated = %+v, want active in the result and the table", on)
	}
	assertTokens(t, pool, map[string]tokenState{"budi-laptop": tokenRevoked, "budi-phone": tokenRevoked})
}

// Merchant dinonaktifkan lewat baris users yang sama; baris merchants tidak berubah.
func TestSetAccountActive_Merchant(t *testing.T) {
	pool := testdb.New(t)
	users := postgres.NewUserRepository(pool)
	toko, _, err := users.CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("toko"))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}

	got, err := users.SetAccountActive(t.Context(), toko.ID, false)
	if err != nil || got.IsActive || got.Role != domain.RoleMerchant {
		t.Errorf("SetAccountActive = %+v, %v; want an inactive merchant", got, err)
	}
}

// Akun admin, termasuk milik admin pemanggil sendiri, tidak bisa dinonaktifkan lewat panel:
// tidak ada yang berubah, juga sesinya.
func TestSetAccountActive_AdminProtected(t *testing.T) {
	pool := testdb.New(t)
	users := postgres.NewUserRepository(pool)
	admin, err := users.CreateAdmin(t.Context(), "admin@paywaysim.id", "hash")
	if err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	issue(t, postgres.NewRefreshTokenRepository(pool), admin.ID, "admin-laptop", time.Hour)
	exec(t, pool, "UPDATE users SET updated_at = $2 WHERE id = $1", admin.ID, listBase)

	if _, err := users.SetAccountActive(t.Context(), admin.ID, false); !errors.Is(err, domain.ErrAdminAccountProtected) {
		t.Fatalf("err = %v, want ErrAdminAccountProtected", err)
	}
	if !queryBool(t, pool, "SELECT is_active AND updated_at = $2 FROM users WHERE id = $1", admin.ID, listBase) {
		t.Error("admin row changed")
	}
	assertTokens(t, pool, map[string]tokenState{"admin-laptop": tokenActive})
}

func TestSetAccountActive_NotFound(t *testing.T) {
	users := postgres.NewUserRepository(testdb.New(t))

	if _, err := users.SetAccountActive(t.Context(), uuid.New(), false); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("err = %v, want ErrUserNotFound", err)
	}
}

// Status dan pencabutan sesi satu transaction: bila pencabutan gagal, akun tetap aktif, supaya tidak
// ada akun nonaktif yang sesinya masih hidup.
func TestSetAccountActive_RollsBackWhenRevokeFails(t *testing.T) {
	pool := testdb.New(t)
	users := postgres.NewUserRepository(pool)
	budi := createUser(t, pool, "budi@example.com")
	issue(t, postgres.NewRefreshTokenRepository(pool), budi.ID, "budi-laptop", time.Hour)
	exec(t, pool, `
		CREATE FUNCTION fail_revoke() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'forced failure'; END $$;
		CREATE TRIGGER fail_revoke BEFORE UPDATE ON refresh_tokens FOR EACH ROW EXECUTE FUNCTION fail_revoke();`)

	_, err := users.SetAccountActive(t.Context(), budi.ID, false)
	if err == nil || errors.Is(err, domain.ErrUserNotFound) || errors.Is(err, domain.ErrAdminAccountProtected) {
		t.Fatalf("err = %v, want a database error", err)
	}
	if !queryBool(t, pool, "SELECT is_active FROM users WHERE id = $1", budi.ID) {
		t.Error("account was deactivated although its sessions were not revoked")
	}
	assertTokens(t, pool, map[string]tokenState{"budi-laptop": tokenActive})
}

// Mengaktifkan akun yang sudah aktif (kirim ulang dari panel) tidak boleh mengeluarkan pemiliknya.
func TestSetAccountActive_ActivateKeepsSessions(t *testing.T) {
	pool := testdb.New(t)
	users := postgres.NewUserRepository(pool)
	budi := createUser(t, pool, "budi@example.com")
	issue(t, postgres.NewRefreshTokenRepository(pool), budi.ID, "budi-laptop", time.Hour)

	if _, err := users.SetAccountActive(t.Context(), budi.ID, true); err != nil {
		t.Fatalf("activate: %v", err)
	}
	assertTokens(t, pool, map[string]tokenState{"budi-laptop": tokenActive})
}

// COMMIT yang gagal membatalkan status dan pencabutan sesi bersama. Constraint trigger tertunda baru
// berjalan saat COMMIT, jadi semua statement berhasil dan yang gagal hanya COMMIT-nya: pencabutan
// yang dijalankan di luar transaction akan tetap tersimpan.
func TestSetAccountActive_RollsBackWhenCommitFails(t *testing.T) {
	pool := testdb.New(t)
	users := postgres.NewUserRepository(pool)
	budi := createUser(t, pool, "budi@example.com")
	issue(t, postgres.NewRefreshTokenRepository(pool), budi.ID, "budi-laptop", time.Hour)
	exec(t, pool, `
		CREATE FUNCTION fail_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'forced commit failure'; END $$;
		CREATE CONSTRAINT TRIGGER fail_commit AFTER UPDATE ON users
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION fail_commit();`)

	if _, err := users.SetAccountActive(t.Context(), budi.ID, false); err == nil {
		t.Fatal("err = nil, want the commit failure")
	}
	if !queryBool(t, pool, "SELECT is_active FROM users WHERE id = $1", budi.ID) {
		t.Error("account was deactivated although the commit failed")
	}
	assertTokens(t, pool, map[string]tokenState{"budi-laptop": tokenActive})
}

// Refresh milik Budi sedang berjalan: memegang lock user dan sudah menyimpan token baru, belum COMMIT.
// Penonaktifan menunggu lock itu, lalu mencabut token baru tersebut juga. Bila pencabutan dijalankan
// sebelum lock didapat, token baru lolos dan akun nonaktif punya sesi hidup selama 7 hari.
func TestSetAccountActive_WaitsForInFlightRefresh(t *testing.T) {
	pool := testdb.New(t)
	users := postgres.NewUserRepository(pool)
	budi := createUser(t, pool, "budi@example.com")

	inFlight, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = inFlight.Rollback(context.Background()) }()
	if _, err := inFlight.Exec(t.Context(), "SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE", budi.ID); err != nil {
		t.Fatalf("lock user: %v", err)
	}
	if _, err := inFlight.Exec(t.Context(),
		"INSERT INTO refresh_tokens (user_id, token_hash, expires_at) VALUES ($1, 'hash-in-flight', now() + interval '1 hour')",
		budi.ID); err != nil {
		t.Fatalf("insert in-flight token: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := users.SetAccountActive(t.Context(), budi.ID, false)
		done <- err
	}()
	if !waitForLockWaiters(t, pool, 1) {
		t.Error("deactivation did not wait for the user lock")
	}
	if err := inFlight.Commit(t.Context()); err != nil {
		t.Fatalf("commit in-flight refresh: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	assertTokens(t, pool, map[string]tokenState{"hash-in-flight": tokenRevoked})
}

func TestSetAccountActive_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	users := postgres.NewUserRepository(pool)
	pool.Close()

	_, err := users.SetAccountActive(t.Context(), uuid.New(), false)
	if err == nil || errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("err = %v, want a database error", err)
	}
}
