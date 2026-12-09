//go:build integration

package postgres_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSimulatedTopup(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 5_050) // Rp50,50
	req := domain.SimulatedTopupRequest{
		UserID:      budi.UserID,
		Amount:      10_000_000, // Rp100.000,00
		ReferenceID: uuid.New(),
	}

	got, err := repo.SimulatedTopup(t.Context(), req)
	if err != nil {
		t.Fatalf("SimulatedTopup: %v", err)
	}
	if got.ReferenceID != req.ReferenceID || got.WalletID != budi.ID || got.Amount != req.Amount ||
		got.BalanceAfter != 10_005_050 {
		t.Errorf("topup = %+v, want Rp100.000,00 into Budi's wallet leaving Rp100.050,50", got)
	}
	assertUTC(t, got.CreatedAt)

	assertBalance(t, pool, budi.ID, "100050.50")
	assertLedger(t, pool, req.ReferenceID, []ledgerRow{
		{budi.ID, "topup_simulated", "100000.00", "100050.50"},
	})
	if !queryBool(t, pool, "SELECT updated_at > created_at FROM wallets WHERE id = $1", budi.ID) {
		t.Error("wallet updated_at was not set")
	}
}

// Setiap penolakan membatalkan seluruh transaction: saldo dan ledger tidak berubah.
func TestSimulatedTopup_Rejected(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, pool *pgxpool.Pool, req *domain.SimulatedTopupRequest)
		wantErr error
	}{
		{
			name:    "zero amount",
			prepare: func(_ *testing.T, _ *pgxpool.Pool, req *domain.SimulatedTopupRequest) { req.Amount = 0 },
			wantErr: domain.ErrInvalidAmount,
		},
		{
			name: "inactive account",
			prepare: func(t *testing.T, pool *pgxpool.Pool, req *domain.SimulatedTopupRequest) {
				exec(t, pool, "UPDATE users SET is_active = false WHERE id = $1", req.UserID)
			},
			wantErr: domain.ErrUserInactive,
		},
		{
			name:    "unknown account",
			prepare: func(_ *testing.T, _ *pgxpool.Pool, req *domain.SimulatedTopupRequest) { req.UserID = uuid.New() },
			wantErr: domain.ErrWalletNotFound,
		},
		{
			name: "merchant account without wallet",
			prepare: func(t *testing.T, pool *pgxpool.Pool, req *domain.SimulatedTopupRequest) {
				merchant, _, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
					t.Context(), "toko@example.com", "hash", newMerchant("key"))
				if err != nil {
					t.Fatalf("CreateUserWithMerchant: %v", err)
				}
				req.UserID = merchant.ID
			},
			wantErr: domain.ErrWalletNotFound,
		},
		{
			name: "balance limit",
			prepare: func(t *testing.T, pool *pgxpool.Pool, req *domain.SimulatedTopupRequest) {
				exec(t, pool, "UPDATE wallets SET balance = $2::numeric * 0.01 WHERE user_id = $1",
					req.UserID, int64(domain.MaxMoney-1))
			},
			wantErr: domain.ErrBalanceLimitExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testdb.New(t)
			repo := postgres.NewWalletRepository(pool)
			budi := walletWithBalance(t, pool, "budi@example.com", 10_000)
			req := domain.SimulatedTopupRequest{UserID: budi.UserID, Amount: 100, ReferenceID: uuid.New()}
			tt.prepare(t, pool, &req)
			budiBefore := queryString(t, pool, "SELECT balance::text FROM wallets WHERE id = $1", budi.ID)

			got, err := repo.SimulatedTopup(t.Context(), req)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if got != (domain.SimulatedTopup{}) {
				t.Errorf("topup = %+v, want zero value", got)
			}
			assertBalance(t, pool, budi.ID, budiBefore)
			if n := countRows(t, pool, "transactions"); n != 0 {
				t.Errorf("transactions has %d rows, want 0", n)
			}
		})
	}
}

// Backstop idempotency: ReferenceID yang sama tidak pernah menambah saldo dua kali, walau catatan
// Redis sudah hilang dan request sampai ke database lagi.
func TestSimulatedTopup_SameReference(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)
	sari := walletWithBalance(t, pool, "sari@example.com", 0)
	req := domain.SimulatedTopupRequest{UserID: budi.UserID, Amount: 1_000_000, ReferenceID: uuid.New()}
	first, err := repo.SimulatedTopup(t.Context(), req)
	if err != nil {
		t.Fatalf("first SimulatedTopup: %v", err)
	}

	// Isi sama: hasil pertama dikembalikan lagi, termasuk saldo saat itu.
	again, err := repo.SimulatedTopup(t.Context(), req)
	if err != nil || again != first {
		t.Errorf("repeated SimulatedTopup = %+v, %v; want %+v", again, err, first)
	}

	// Isi beda dengan ReferenceID sama ditolak, bukan dijalankan sebagai top-up baru.
	otherAmount, otherUser := req, req
	otherAmount.Amount = 2_000_000
	otherUser.UserID = sari.UserID
	for name, r := range map[string]domain.SimulatedTopupRequest{"amount": otherAmount, "user": otherUser} {
		if _, err := repo.SimulatedTopup(t.Context(), r); !errors.Is(err, domain.ErrReferenceReused) {
			t.Errorf("different %s: err = %v, want ErrReferenceReused", name, err)
		}
	}

	assertBalance(t, pool, budi.ID, "10000.00")
	assertBalance(t, pool, sari.ID, "0.00")
	if n := countRows(t, pool, "transactions"); n != 1 {
		t.Errorf("transactions has %d rows, want 1", n)
	}
}

// ReferenceID milik event lain (transfer) tidak boleh dibaca sebagai top-up yang sudah tercatat.
func TestSimulatedTopup_ReferenceOfAnotherEvent(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 10_000)
	sari := walletWithBalance(t, pool, "sari@example.com", 0)
	ref := uuid.New()
	_, err := repo.Transfer(t.Context(), domain.TransferRequest{
		SenderUserID: budi.UserID, RecipientWalletID: sari.ID, Amount: 2_500, ReferenceID: ref,
	})
	if err != nil {
		t.Fatalf("Transfer: %v", err)
	}

	for _, w := range []domain.Wallet{budi, sari} {
		_, err := repo.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{UserID: w.UserID, Amount: 2_500, ReferenceID: ref})
		if !errors.Is(err, domain.ErrReferenceReused) {
			t.Errorf("wallet %s: err = %v, want ErrReferenceReused", w.ID, err)
		}
	}

	// Satu baris jenis lain dengan wallet dan nominal sama (mis. top-up Midtrans kelak) juga bukan
	// top-up simulasi. Ditulis langsung, karena belum ada kode yang mencatat jenis topup.
	midtransRef := uuid.New()
	exec(t, pool, `INSERT INTO transactions (wallet_id, type, amount, balance_after, reference_id)
		VALUES ($1, 'topup', 25.00, 75.00, $2)`, budi.ID, midtransRef)
	_, err = repo.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{UserID: budi.UserID, Amount: 2_500, ReferenceID: midtransRef})
	if !errors.Is(err, domain.ErrReferenceReused) {
		t.Errorf("reference of a topup entry: err = %v, want ErrReferenceReused", err)
	}

	// Baris topup_simulated yang cocok, tapi reference-nya juga dipakai baris lain: itu bukan satu
	// top-up simulasi, walau baris pertama (urut type) terlihat persis seperti replay-nya.
	sharedRef := uuid.New()
	exec(t, pool, `INSERT INTO transactions (wallet_id, type, amount, balance_after, reference_id)
		VALUES ($1, 'topup_simulated', 25.00, 75.00, $3), ($2, 'transfer_in', 25.00, 50.00, $3)`,
		budi.ID, sari.ID, sharedRef)
	_, err = repo.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{UserID: budi.UserID, Amount: 2_500, ReferenceID: sharedRef})
	if !errors.Is(err, domain.ErrReferenceReused) {
		t.Errorf("reference shared with another row: err = %v, want ErrReferenceReused", err)
	}

	assertBalance(t, pool, budi.ID, "75.00")
	assertBalance(t, pool, sari.ID, "25.00")
}

// Banyak top-up bersamaan ke satu wallet. Tanpa gembok baris, beberapa transaction membaca saldo
// lama yang sama lalu saling menimpa (lost update): semua sukses, tapi sebagian uang hilang.
func TestSimulatedTopup_Concurrent(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)

	const n = 20 // 20 × Rp10,00
	errs := concurrently(t, pool, n, func(int) error {
		_, err := repo.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{
			UserID: budi.UserID, Amount: 1_000, ReferenceID: uuid.New(),
		})
		return err
	})
	for i, err := range errs {
		if err != nil {
			t.Errorf("topup %d: %v", i, err)
		}
	}

	assertBalance(t, pool, budi.ID, "200.00")
	// Setiap top-up melihat saldo hasil top-up sebelumnya, jadi balance_after 10,00 sampai 200,00
	// tanpa kembar. Dibandingkan urut dari terkecil, karena urutan selesainya tidak bisa ditebak.
	want := make([]string, n)
	for i := range want {
		want[i] = fmt.Sprintf("%d.00", (i+1)*10)
	}
	assertBalancesAfter(t, pool, budi.ID, "topup_simulated", want...)
}

// Database yang tidak bisa dihubungi tidak boleh menyamar jadi penolakan aturan bisnis.
func TestSimulatedTopup_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	pool.Close()

	_, err := repo.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{
		UserID: uuid.New(), Amount: 100, ReferenceID: uuid.New(),
	})
	if err == nil || errors.Is(err, domain.ErrWalletNotFound) {
		t.Errorf("err = %v, want a database error", err)
	}
}
