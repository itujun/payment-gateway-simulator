//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// tokenState adalah keadaan satu baris refresh_tokens, dicari lewat hash-nya.
type tokenState int

const (
	tokenMissing tokenState = iota
	tokenActive
	tokenRevoked
)

func (s tokenState) String() string {
	return [...]string{"missing", "active", "revoked"}[s]
}

func TestCreateRefreshToken(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefreshTokenRepository(pool)
	user := createUser(t, pool, "budi@example.com")

	expiresAt := time.Now().Add(time.Hour)
	if err := repo.CreateRefreshToken(t.Context(), user.ID, "hash-a", expiresAt); err != nil {
		t.Fatalf("CreateRefreshToken: %v", err)
	}
	assertTokens(t, pool, map[string]tokenState{"hash-a": tokenActive})

	if err := repo.CreateRefreshToken(t.Context(), user.ID, "hash-a", expiresAt); err == nil {
		t.Error("duplicate hash: want error from UNIQUE token_hash")
	}
	if err := repo.CreateRefreshToken(t.Context(), uuid.New(), "hash-b", expiresAt); err == nil {
		t.Error("unknown user: want error from the foreign key")
	}
}

func TestRotateRefreshToken(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefreshTokenRepository(pool)
	user := createUser(t, pool, "budi@example.com")
	issue(t, repo, user.ID, "hash-a", time.Hour)

	newExpiry := time.Now().Add(7 * 24 * time.Hour).Truncate(time.Microsecond)
	owner, err := repo.RotateRefreshToken(t.Context(), "hash-a", "hash-b", newExpiry)
	if err != nil {
		t.Fatalf("RotateRefreshToken: %v", err)
	}

	if owner.ID != user.ID || owner.Role != domain.RoleUser {
		t.Errorf("owner = %+v, want %v", owner, user.ID)
	}
	assertUTC(t, owner.CreatedAt)
	assertTokens(t, pool, map[string]tokenState{"hash-a": tokenRevoked, "hash-b": tokenActive})

	var stored time.Time
	if err := pool.QueryRow(t.Context(), "SELECT expires_at FROM refresh_tokens WHERE token_hash = 'hash-b'").Scan(&stored); err != nil {
		t.Fatalf("read expires_at: %v", err)
	}
	if !stored.Equal(newExpiry) {
		t.Errorf("expires_at = %v, want %v", stored, newExpiry)
	}
}

// Token tidak dikenal dan token kedaluwarsa ditolak tanpa mengubah apa pun.
func TestRotateRefreshToken_NotFound(t *testing.T) {
	tests := []struct {
		name    string
		oldHash string
	}{
		{name: "unknown token", oldHash: "hash-unknown"},
		{name: "expired token", oldHash: "hash-expired"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testdb.New(t)
			repo := postgres.NewRefreshTokenRepository(pool)
			user := createUser(t, pool, "budi@example.com")
			issue(t, repo, user.ID, "hash-active", time.Hour)
			issue(t, repo, user.ID, "hash-expired", -time.Minute)

			_, err := repo.RotateRefreshToken(t.Context(), tt.oldHash, "hash-new", time.Now().Add(time.Hour))
			if !errors.Is(err, domain.ErrRefreshTokenNotFound) {
				t.Errorf("err = %v, want ErrRefreshTokenNotFound", err)
			}
			assertTokens(t, pool, map[string]tokenState{
				"hash-active":  tokenActive,
				"hash-expired": tokenActive,
				"hash-new":     tokenMissing,
			})
		})
	}
}

// Token yang sudah dicabut dipakai lagi: semua token user itu dicabut, user lain tidak tersentuh,
// dan penolakan ini tetap di-COMMIT (bukan ROLLBACK).
func TestRotateRefreshToken_Reuse(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefreshTokenRepository(pool)
	user := createUser(t, pool, "budi@example.com")
	other := createUser(t, pool, "lain@example.com")
	issue(t, repo, user.ID, "hash-a", time.Hour)
	issue(t, repo, user.ID, "hash-laptop", time.Hour)
	issue(t, repo, other.ID, "hash-other", time.Hour)

	if _, err := repo.RotateRefreshToken(t.Context(), "hash-a", "hash-b", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("first rotation: %v", err)
	}
	_, err := repo.RotateRefreshToken(t.Context(), "hash-a", "hash-c", time.Now().Add(time.Hour))
	if !errors.Is(err, domain.ErrRefreshTokenReused) {
		t.Fatalf("err = %v, want ErrRefreshTokenReused", err)
	}

	assertTokens(t, pool, map[string]tokenState{
		"hash-a":      tokenRevoked,
		"hash-b":      tokenRevoked,
		"hash-laptop": tokenRevoked,
		"hash-c":      tokenMissing,
		"hash-other":  tokenActive,
	})
}

// Akun nonaktif: token lama dicabut (di-COMMIT), pengganti tidak disimpan.
func TestRotateRefreshToken_InactiveUser(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefreshTokenRepository(pool)
	user := createUser(t, pool, "budi@example.com")
	issue(t, repo, user.ID, "hash-a", time.Hour)
	if _, err := pool.Exec(t.Context(), "UPDATE users SET is_active = false WHERE id = $1", user.ID); err != nil {
		t.Fatalf("deactivate user: %v", err)
	}

	_, err := repo.RotateRefreshToken(t.Context(), "hash-a", "hash-b", time.Now().Add(time.Hour))
	if !errors.Is(err, domain.ErrUserInactive) {
		t.Fatalf("err = %v, want ErrUserInactive", err)
	}
	assertTokens(t, pool, map[string]tokenState{"hash-a": tokenRevoked, "hash-b": tokenMissing})
}

// Request bersamaan dengan token yang sama (mis. salinan curian dipakai bersamaan dengan aslinya):
// tepat satu yang sukses, sisanya terbaca sebagai pemakaian ulang, dan akhirnya semua token dicabut.
func TestRotateRefreshToken_Concurrent(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefreshTokenRepository(pool)
	user := createUser(t, pool, "budi@example.com")
	issue(t, repo, user.ID, "hash-a", time.Hour)

	const n = 10
	errs := concurrently(t, pool, n, func(i int) error {
		_, err := repo.RotateRefreshToken(t.Context(), "hash-a", fmt.Sprintf("hash-new-%d", i), time.Now().Add(time.Hour))
		return err
	})

	rotated, reused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			rotated++
		case errors.Is(err, domain.ErrRefreshTokenReused):
			reused++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if rotated != 1 || reused != n-1 {
		t.Errorf("rotated %d, reused %d, want 1 and %d", rotated, reused, n-1)
	}
	var active int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM refresh_tokens WHERE NOT revoked").Scan(&active); err != nil {
		t.Fatalf("count active tokens: %v", err)
	}
	if active != 0 {
		t.Errorf("%d active tokens, want 0 after reuse detection", active)
	}
}

// Alasan lock user: saat pemakaian ulang terdeteksi, rotation lain milik user yang sama bisa sedang
// menyimpan token pengganti yang belum di-COMMIT. Tanpa lock, pencabutan massal tidak melihat token itu
// dan pencuri lolos dengan sesi baru. Rotation lain itu ditiru dengan transaction manual.
func TestRotateRefreshToken_ReuseWaitsForInFlightRotation(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefreshTokenRepository(pool)
	user := createUser(t, pool, "budi@example.com")
	issue(t, repo, user.ID, "hash-a", time.Hour)
	if _, err := repo.RotateRefreshToken(t.Context(), "hash-a", "hash-b", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("first rotation: %v", err)
	}

	// Rotation lain yang sedang berjalan: memegang lock user dan sudah menyimpan pengganti, belum COMMIT.
	inFlight, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = inFlight.Rollback(context.Background()) }()
	if _, err := inFlight.Exec(t.Context(), "SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE", user.ID); err != nil {
		t.Fatalf("lock user: %v", err)
	}
	if _, err := inFlight.Exec(t.Context(),
		"INSERT INTO refresh_tokens (user_id, token_hash, expires_at) VALUES ($1, 'hash-in-flight', now() + interval '1 hour')",
		user.ID); err != nil {
		t.Fatalf("insert in-flight token: %v", err)
	}

	// Pencuri memakai ulang token A sementara rotation di atas belum selesai.
	done := make(chan error, 1)
	go func() {
		_, err := repo.RotateRefreshToken(t.Context(), "hash-a", "hash-c", time.Now().Add(time.Hour))
		done <- err
	}()

	if !waitForLockWaiters(t, pool, 1) {
		t.Error("reuse detection did not wait for the user lock")
	}
	if err := inFlight.Commit(t.Context()); err != nil {
		t.Fatalf("commit in-flight rotation: %v", err)
	}
	if err := <-done; !errors.Is(err, domain.ErrRefreshTokenReused) {
		t.Fatalf("err = %v, want ErrRefreshTokenReused", err)
	}
	assertTokens(t, pool, map[string]tokenState{"hash-b": tokenRevoked, "hash-in-flight": tokenRevoked})
}

// waitForLockWaiters menunggu sampai paling sedikit n sesi di database ini tertahan lock baris,
// paling lama 5 detik.
func waitForLockWaiters(t *testing.T, pool *pgxpool.Pool, n int) bool {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var waiting int
		err := pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		if err != nil {
			t.Fatalf("read pg_stat_activity: %v", err)
		}
		if waiting >= n {
			return true
		}
	}
	return false
}

// Logout hanya mencabut satu token, dan token tak dikenal atau sudah dicabut bukan error.
func TestRevokeRefreshToken(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefreshTokenRepository(pool)
	user := createUser(t, pool, "budi@example.com")
	issue(t, repo, user.ID, "hash-laptop", time.Hour)
	issue(t, repo, user.ID, "hash-phone", time.Hour)

	for _, hash := range []string{"hash-laptop", "hash-laptop", "hash-unknown"} {
		if err := repo.RevokeRefreshToken(t.Context(), hash); err != nil {
			t.Errorf("RevokeRefreshToken(%s): %v", hash, err)
		}
	}
	assertTokens(t, pool, map[string]tokenState{"hash-laptop": tokenRevoked, "hash-phone": tokenActive})
}

// Database yang tidak bisa dihubungi tidak boleh menyamar jadi penolakan token (401):
// handler harus menjawab 500 dan cookie tidak dihapus.
func TestRefreshTokenRepository_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefreshTokenRepository(pool)
	pool.Close()

	_, err := repo.RotateRefreshToken(t.Context(), "hash-a", "hash-b", time.Now().Add(time.Hour))
	if err == nil || errors.Is(err, domain.ErrRefreshTokenNotFound) || errors.Is(err, domain.ErrRefreshTokenReused) {
		t.Errorf("RotateRefreshToken: err = %v, want a database error", err)
	}
	if err := repo.RevokeRefreshToken(t.Context(), "hash-a"); err == nil {
		t.Error("RevokeRefreshToken: want a database error")
	}
}

func createUser(t *testing.T, pool *pgxpool.Pool, email string) domain.User {
	t.Helper()
	user, err := postgres.NewUserRepository(pool).CreateUserWithWallet(t.Context(), email, "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return user
}

// issue menyimpan token yang berlaku selama ttl dari sekarang; ttl negatif = sudah kedaluwarsa.
func issue(t *testing.T, repo *postgres.RefreshTokenRepository, userID uuid.UUID, hash string, ttl time.Duration) {
	t.Helper()
	if err := repo.CreateRefreshToken(t.Context(), userID, hash, time.Now().Add(ttl)); err != nil {
		t.Fatalf("create refresh token %s: %v", hash, err)
	}
}

func assertTokens(t *testing.T, pool *pgxpool.Pool, want map[string]tokenState) {
	t.Helper()
	for hash, wantState := range want {
		var revoked bool
		got := tokenMissing
		err := pool.QueryRow(t.Context(), "SELECT revoked FROM refresh_tokens WHERE token_hash = $1", hash).Scan(&revoked)
		switch {
		case err == nil && revoked:
			got = tokenRevoked
		case err == nil:
			got = tokenActive
		case !errors.Is(err, pgx.ErrNoRows):
			t.Fatalf("read token %s: %v", hash, err)
		}
		if got != wantState {
			t.Errorf("token %s is %v, want %v", hash, got, wantState)
		}
	}
}
