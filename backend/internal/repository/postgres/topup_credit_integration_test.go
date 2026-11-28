//go:build integration

package postgres_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// topupFor membuat top-up pending sebesar amount untuk wallet w.
func topupFor(t *testing.T, pool *pgxpool.Pool, w domain.Wallet, amount domain.Money) domain.Topup {
	t.Helper()
	topup, err := postgres.NewTopupRepository(pool).CreateTopup(t.Context(), w.ID, amount)
	if err != nil {
		t.Fatalf("CreateTopup: %v", err)
	}
	return topup
}

func TestCreditTopup(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 5_050) // Rp50,50
	topup := topupFor(t, pool, budi, 5_000_000)                   // Rp50.000,00

	if err := repo.CreditTopup(t.Context(), topup.ID); err != nil {
		t.Fatalf("CreditTopup: %v", err)
	}

	assertBalance(t, pool, budi.ID, "50050.50")
	// Satu baris ledger topup, reference_id = id top-up, balance_after = saldo baru.
	assertLedger(t, pool, topup.ID, []ledgerRow{{walletID: budi.ID, typ: "topup", amount: "50000.00", balanceAfter: "50050.50"}})
	if got := topupRowOf(t, pool, topup.ID); got.status != "paid" {
		t.Errorf("status = %q, want paid", got.status)
	}
	if !queryBool(t, pool, "SELECT paid_at IS NOT NULL AND updated_at > created_at FROM topups WHERE id = $1", topup.ID) {
		t.Error("paid_at or updated_at was not set")
	}
	if !queryBool(t, pool, "SELECT updated_at > created_at FROM wallets WHERE id = $1", budi.ID) {
		t.Error("wallet updated_at was not set")
	}

	// Kredit kedua untuk top-up yang sama ditolak tanpa mengubah apa pun.
	if err := repo.CreditTopup(t.Context(), topup.ID); !errors.Is(err, domain.ErrTopupNotPending) {
		t.Errorf("second credit err = %v, want %v", err, domain.ErrTopupNotPending)
	}
	assertBalance(t, pool, budi.ID, "50050.50")
	if n := countRows(t, pool, "transactions"); n != 1 {
		t.Errorf("transactions has %d rows, want 1", n)
	}
}

// Uang sudah dibayar di Midtrans, jadi pemilik yang sudah dinonaktifkan tetap dikredit (beda dengan
// top-up simulasi, yang diminta user sendiri).
func TestCreditTopup_InactiveOwner(t *testing.T) {
	pool := testdb.New(t)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)
	topup := topupFor(t, pool, budi, 1_000_000)
	exec(t, pool, "UPDATE users SET is_active = false WHERE id = $1", budi.UserID)

	if err := postgres.NewTopupRepository(pool).CreditTopup(t.Context(), topup.ID); err != nil {
		t.Fatalf("CreditTopup: %v", err)
	}
	assertBalance(t, pool, budi.ID, "10000.00")
}

func TestCreditTopup_NotPending(t *testing.T) {
	for _, status := range []domain.TopupStatus{domain.TopupPaid, domain.TopupFailed, domain.TopupExpired} {
		t.Run(string(status), func(t *testing.T) {
			pool := testdb.New(t)
			topup := topupWithStatus(t, pool, status)

			if err := postgres.NewTopupRepository(pool).CreditTopup(t.Context(), topup.ID); !errors.Is(err, domain.ErrTopupNotPending) {
				t.Errorf("err = %v, want %v", err, domain.ErrTopupNotPending)
			}
			assertBalance(t, pool, topup.WalletID, "0.00")
			if n := countRows(t, pool, "transactions"); n != 0 {
				t.Errorf("transactions has %d rows, want 0", n)
			}
		})
	}
	t.Run("unknown topup", func(t *testing.T) {
		repo := postgres.NewTopupRepository(testdb.New(t))
		if err := repo.CreditTopup(t.Context(), uuid.New()); !errors.Is(err, domain.ErrTopupNotPending) {
			t.Errorf("err = %v, want %v", err, domain.ErrTopupNotPending)
		}
	})
}

// Saldo yang akan melewati MaxMoney: semuanya dibatalkan, top-up tetap pending.
func TestCreditTopup_BalanceLimit(t *testing.T) {
	pool := testdb.New(t)
	budi := walletWithBalance(t, pool, "budi@example.com", domain.MaxMoney-999_999)
	topup := topupFor(t, pool, budi, 1_000_000)

	err := postgres.NewTopupRepository(pool).CreditTopup(t.Context(), topup.ID)
	if !errors.Is(err, domain.ErrBalanceLimitExceeded) {
		t.Fatalf("err = %v, want %v", err, domain.ErrBalanceLimitExceeded)
	}
	assertBalance(t, pool, budi.ID, (domain.MaxMoney - 999_999).String())
	if got := topupRowOf(t, pool, topup.ID); got.status != "pending" {
		t.Errorf("status = %q, want pending", got.status)
	}
	if n := countRows(t, pool, "transactions"); n != 0 {
		t.Errorf("transactions has %d rows, want 0", n)
	}
}

// Langkah terakhir yang gagal (ledger) membatalkan saldo dan status juga: ketiganya satu transaction.
func TestCreditTopup_RollbackOnLedgerFailure(t *testing.T) {
	pool := testdb.New(t)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)
	topup := topupFor(t, pool, budi, 1_000_000)
	failLedgerInserts(t, pool, "topup")

	err := postgres.NewTopupRepository(pool).CreditTopup(t.Context(), topup.ID)
	if err == nil || errors.Is(err, domain.ErrTopupNotPending) {
		t.Fatalf("err = %v, want the forced ledger failure", err)
	}
	assertBalance(t, pool, budi.ID, "0.00")
	if got := topupRowOf(t, pool, topup.ID); got.status != "pending" {
		t.Errorf("status = %q, want pending", got.status)
	}
}

// Midtrans bisa mengirim settlement yang sama berkali-kali hampir bersamaan. Lock baris topups
// membuat tepat satu yang mengkredit; sisanya melihat paid. Di PaySim, tanpa lock ini satu
// pembayaran Rp50.000 terkredit 5 sampai 10 kali.
func TestCreditTopup_ConcurrentSameTopup(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)
	topup := topupFor(t, pool, budi, 5_000_000)

	errs := concurrently(t, pool, 20, func(int) error { return repo.CreditTopup(t.Context(), topup.ID) })

	credited := 0
	for i, err := range errs {
		switch {
		case err == nil:
			credited++
		case !errors.Is(err, domain.ErrTopupNotPending):
			t.Errorf("credit %d: unexpected error %v", i, err)
		}
	}
	if credited != 1 {
		t.Errorf("%d credits succeeded, want exactly 1", credited)
	}
	assertBalance(t, pool, budi.ID, "50000.00")
	assertLedger(t, pool, topup.ID, []ledgerRow{{walletID: budi.ID, typ: "topup", amount: "50000.00", balanceAfter: "50000.00"}})
}

// Kredit beberapa top-up dan top-up simulasi bersamaan di wallet yang sama: semuanya berhasil tanpa
// deadlock (urutan lock topups → wallets; jalur simulasi hanya mengunci wallet), dan tidak ada
// kredit yang hilang.
func TestCreditTopup_ConcurrentWithSimulatedTopups(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewTopupRepository(pool)
	wallets := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)
	topups := make([]domain.Topup, 10)
	for i := range topups {
		topups[i] = topupFor(t, pool, budi, 1_000_000)
	}

	errs := concurrently(t, pool, 20, func(i int) error {
		if i < len(topups) {
			return repo.CreditTopup(t.Context(), topups[i].ID)
		}
		_, err := wallets.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{
			UserID: budi.UserID, Amount: 1_000_000, ReferenceID: uuid.New(),
		})
		return err
	})

	for i, err := range errs {
		if err != nil {
			t.Errorf("operation %d: %v", i, err)
		}
	}
	assertBalance(t, pool, budi.ID, "200000.00")
	// balance_after kedua jenis digabung harus tepat 10.000, 20.000, ..., 200.000 tanpa kembar.
	var distinct, maxAfter string
	if err := pool.QueryRow(t.Context(), `
		SELECT count(DISTINCT balance_after)::text, max(balance_after)::text FROM transactions WHERE wallet_id = $1`,
		budi.ID).Scan(&distinct, &maxAfter); err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if distinct != "20" || maxAfter != "200000.00" {
		t.Errorf("ledger has %s distinct balance_after up to %s, want 20 up to 200000.00", distinct, maxAfter)
	}
}
