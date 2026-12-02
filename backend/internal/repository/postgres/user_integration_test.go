//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCreateUserWithWallet(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)

	user, err := repo.CreateUserWithWallet(t.Context(), "budi@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUserWithWallet: %v", err)
	}

	if user.ID.Version() != 7 {
		t.Errorf("id version = %d, want 7 (uuidv7)", user.ID.Version())
	}
	if user.Email != "budi@example.com" || user.Role != domain.RoleUser || !user.IsActive {
		t.Errorf("user = %+v, want active role user", user)
	}
	assertUTC(t, user.CreatedAt, user.UpdatedAt)

	// Wallet ikut dibuat dengan saldo nol.
	if got := queryString(t, pool, "SELECT balance::text FROM wallets WHERE user_id = $1", user.ID); got != "0.00" {
		t.Errorf("wallet balance = %q, want 0.00", got)
	}
}

func TestCreateUserWithWallet_DuplicateEmail(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)

	if _, err := repo.CreateUserWithWallet(t.Context(), "budi@example.com", "hash"); err != nil {
		t.Fatalf("first CreateUserWithWallet: %v", err)
	}
	_, err := repo.CreateUserWithWallet(t.Context(), "budi@example.com", "hash")
	if !errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("err = %v, want ErrEmailAlreadyExists", err)
	}
}

// Constraint UNIQUE yang menentukan, bukan SELECT lebih dulu: dari request bersamaan
// dengan email sama, tepat satu yang lolos.
func TestCreateUserWithWallet_ConcurrentSameEmail(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)

	const n = 10
	errs := concurrently(t, pool, n, func(int) error {
		_, err := repo.CreateUserWithWallet(t.Context(), "budi@example.com", "hash")
		return err
	})

	created, duplicates := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, domain.ErrEmailAlreadyExists):
			duplicates++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if created != 1 || duplicates != n-1 {
		t.Errorf("created %d, duplicates %d, want 1 and %d", created, duplicates, n-1)
	}
	if users, wallets := countRows(t, pool, "users"), countRows(t, pool, "wallets"); users != 1 || wallets != 1 {
		t.Errorf("rows: %d users, %d wallets, want 1 each", users, wallets)
	}
}

// INSERT anak yang gagal membatalkan INSERT user di transaction yang sama.
func TestCreateUser_RollsBackWhenChildInsertFails(t *testing.T) {
	tests := []struct {
		name   string
		table  string
		create func(context.Context, *postgres.UserRepository) error
	}{
		{
			name:  "wallet",
			table: "wallets",
			create: func(ctx context.Context, repo *postgres.UserRepository) error {
				_, err := repo.CreateUserWithWallet(ctx, "budi@example.com", "hash")
				return err
			},
		},
		{
			name:  "merchant",
			table: "merchants",
			create: func(ctx context.Context, repo *postgres.UserRepository) error {
				_, _, err := repo.CreateUserWithMerchant(ctx, "toko@example.com", "hash", newMerchant("a"))
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testdb.New(t)
			failInsertsInto(t, pool, tt.table)

			err := tt.create(t.Context(), postgres.NewUserRepository(pool))
			if err == nil || errors.Is(err, domain.ErrEmailAlreadyExists) {
				t.Fatalf("err = %v, want the trigger failure", err)
			}
			if users := countRows(t, pool, "users"); users != 0 {
				t.Errorf("%d users left after rollback, want 0", users)
			}
		})
	}
}

func TestCreateUserWithMerchant(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)

	input := newMerchant("a")
	user, merchant, err := repo.CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", input)
	if err != nil {
		t.Fatalf("CreateUserWithMerchant: %v", err)
	}

	if user.Role != domain.RoleMerchant || !user.IsActive {
		t.Errorf("user = %+v, want active role merchant", user)
	}
	if merchant.ID.Version() != 7 || merchant.UserID != user.ID {
		t.Errorf("merchant id %v (version %d), user id %v, want uuidv7 owned by %v",
			merchant.ID, merchant.ID.Version(), merchant.UserID, user.ID)
	}
	if merchant.BusinessName != input.BusinessName || merchant.APIKeyHash != input.APIKeyHash ||
		merchant.APIKeyPrefix != input.APIKeyPrefix || merchant.WebhookSecretEncrypted != input.WebhookSecretEncrypted {
		t.Errorf("merchant = %+v, want the given fields stored", merchant)
	}
	if merchant.CallbackURL != nil {
		t.Errorf("callback URL = %q, want nil until the merchant sets it", *merchant.CallbackURL)
	}
	assertUTC(t, user.CreatedAt, merchant.CreatedAt, merchant.UpdatedAt)

	if merchant.Balance != 0 {
		t.Errorf("merchant.Balance = %d, want 0", merchant.Balance)
	}
	if got := queryString(t, pool, "SELECT balance::text FROM merchants WHERE id = $1", merchant.ID); got != "0.00" {
		t.Errorf("merchant balance = %q, want 0.00", got)
	}
	// Saldo merchant ada di tabel merchants, jadi merchant tidak punya wallet.
	if wallets := countRows(t, pool, "wallets"); wallets != 0 {
		t.Errorf("%d wallets, want 0 for a merchant", wallets)
	}
}

// Email ganda dipetakan ke ErrEmailAlreadyExists, tapi UNIQUE lain (api_key_hash) tidak boleh
// ikut dipetakan menjadi "email sudah terdaftar".
func TestCreateUserWithMerchant_UniqueViolations(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)

	if _, _, err := repo.CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("same")); err != nil {
		t.Fatalf("first CreateUserWithMerchant: %v", err)
	}
	_, _, err := repo.CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("other"))
	if !errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("same email: err = %v, want ErrEmailAlreadyExists", err)
	}
	_, _, err = repo.CreateUserWithMerchant(t.Context(), "lain@example.com", "hash", newMerchant("same"))
	if err == nil || errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Fatalf("same API key hash: err = %v, want a non-email error", err)
	}
	if users := countRows(t, pool, "users"); users != 1 {
		t.Errorf("%d users, want 1 (second user rolled back)", users)
	}
}

func TestCreateAdmin(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)

	admin, err := repo.CreateAdmin(t.Context(), "admin@paywaysim.id", "hash")
	if err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}

	if admin.Email != "admin@paywaysim.id" || admin.Role != domain.RoleAdmin || !admin.IsActive {
		t.Errorf("admin = %+v, want active role admin", admin)
	}
	assertUTC(t, admin.CreatedAt, admin.UpdatedAt)
	if got := queryString(t, pool, "SELECT role FROM users WHERE id = $1", admin.ID); got != "admin" {
		t.Errorf("stored role = %q, want admin", got)
	}
	// Admin tidak memegang uang, jadi tidak punya wallet maupun profil merchant.
	if wallets, merchants := countRows(t, pool, "wallets"), countRows(t, pool, "merchants"); wallets != 0 || merchants != 0 {
		t.Errorf("%d wallets, %d merchants, want none for an admin", wallets, merchants)
	}
}

// Email admin berbagi constraint UNIQUE dengan user dan merchant: satu email, satu akun.
func TestCreateAdmin_DuplicateEmail(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)

	if _, err := repo.CreateUserWithWallet(t.Context(), "budi@example.com", "hash"); err != nil {
		t.Fatalf("CreateUserWithWallet: %v", err)
	}
	if _, err := repo.CreateAdmin(t.Context(), "admin@paywaysim.id", "hash"); err != nil {
		t.Fatalf("first CreateAdmin: %v", err)
	}

	for _, email := range []string{"budi@example.com", "admin@paywaysim.id"} {
		if _, err := repo.CreateAdmin(t.Context(), email, "hash"); !errors.Is(err, domain.ErrEmailAlreadyExists) {
			t.Errorf("CreateAdmin(%q): err = %v, want ErrEmailAlreadyExists", email, err)
		}
	}
	if got := queryString(t, pool, "SELECT role FROM users WHERE email = 'budi@example.com'"); got != "user" {
		t.Errorf("existing account role = %q, want user (not overwritten)", got)
	}
}

// Database mati tidak boleh terbaca sebagai "email sudah dipakai": operator akan mengira
// admin-nya sudah ada.
func TestCreateAdmin_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)
	pool.Close()

	if _, err := repo.CreateAdmin(t.Context(), "admin@paywaysim.id", "hash"); err == nil || errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("CreateAdmin: err = %v, want a database error", err)
	}
}

func TestGetUser(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)
	created, err := repo.CreateUserWithWallet(t.Context(), "budi@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUserWithWallet: %v", err)
	}

	byEmail, err := repo.GetUserByEmail(t.Context(), "budi@example.com")
	if err != nil || byEmail.ID != created.ID || byEmail.PasswordHash != "hash" {
		t.Errorf("GetUserByEmail = %+v, %v, want the created user", byEmail, err)
	}
	byID, err := repo.GetUserByID(t.Context(), created.ID)
	if err != nil || byID.Email != created.Email {
		t.Errorf("GetUserByID = %+v, %v, want the created user", byID, err)
	}
	assertUTC(t, byEmail.CreatedAt, byID.CreatedAt)

	if _, err := repo.GetUserByEmail(t.Context(), "tidak-ada@example.com"); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("unknown email: err = %v, want ErrUserNotFound", err)
	}
	if _, err := repo.GetUserByID(t.Context(), uuid.New()); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("unknown id: err = %v, want ErrUserNotFound", err)
	}
}

// Database yang tidak bisa dihubungi tidak boleh menyamar jadi "user tidak ada",
// karena login akan menjawabnya sebagai password salah.
func TestGetUser_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewUserRepository(pool)
	pool.Close()

	if _, err := repo.GetUserByEmail(t.Context(), "budi@example.com"); err == nil || errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("GetUserByEmail: err = %v, want a database error", err)
	}
	if _, err := repo.GetUserByID(t.Context(), uuid.New()); err == nil || errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("GetUserByID: err = %v, want a database error", err)
	}
}

// concurrently menjalankan fn n kali bersamaan dan mengembalikan error tiap panggilan.
// Pool dipanaskan dulu dan semua goroutine menunggu satu aba-aba. Tanpa itu, goroutine pertama
// sudah selesai sebelum yang lain selesai membuka koneksi, dan test diam-diam berjalan berurutan.
func concurrently(t *testing.T, pool *pgxpool.Pool, n int, fn func(i int) error) []error {
	t.Helper()

	// Pool dibatasi MaxConns (bawaan max(4, jumlah CPU)); Acquire melebihi batas itu akan menunggu selamanya.
	conns := make([]*pgxpool.Conn, min(n, int(pool.Config().MaxConns)))
	for i := range conns {
		conn, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatalf("warm up pool: %v", err)
		}
		conns[i] = conn
	}
	for _, conn := range conns {
		conn.Release()
	}

	start := make(chan struct{})
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			errs[i] = fn(i)
		})
	}
	close(start)
	wg.Wait()
	return errs
}

// newMerchant membuat input merchant; key membedakan api_key_hash yang UNIQUE.
func newMerchant(key string) domain.Merchant {
	return domain.Merchant{
		BusinessName:           "TokoKopi",
		APIKeyHash:             "api-key-hash-" + key,
		APIKeyPrefix:           "pws_sk_" + key,
		WebhookSecretEncrypted: "v1:secret",
	}
}

// failInsertsInto memasang trigger yang menggagalkan setiap INSERT ke table.
// Aman, karena setiap test punya database sendiri.
func failInsertsInto(t *testing.T, pool *pgxpool.Pool, table string) {
	t.Helper()
	_, err := pool.Exec(t.Context(), fmt.Sprintf(`
		CREATE FUNCTION fail_insert() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'forced failure'; END $$;
		CREATE TRIGGER fail_insert BEFORE INSERT ON %s FOR EACH ROW EXECUTE FUNCTION fail_insert();`, table))
	if err != nil {
		t.Fatalf("install trigger: %v", err)
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func queryString(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&s); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return s
}

// assertUTC memastikan waktu dari repository sudah UTC, bukan zona lokal mesin.
func assertUTC(t *testing.T, times ...time.Time) {
	t.Helper()
	for _, tm := range times {
		if tm.Location() != time.UTC {
			t.Errorf("time %v is in %v, want UTC", tm, tm.Location())
		}
	}
}
