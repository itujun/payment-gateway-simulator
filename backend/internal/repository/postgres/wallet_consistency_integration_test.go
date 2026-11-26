//go:build integration

package postgres_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Test di file ini memeriksa ledger wallet secara keseluruhan, bukan satu operasi: saldo selalu
// bisa dijelaskan oleh baris ledger-nya, juga saat database gagal di tengah transaction dan saat
// banyak operasi berjalan bersamaan.

// Kegagalan paling akhir di dalam transaction: saldo sudah di-UPDATE, lalu INSERT ledger ditolak.
// Penolakan aturan bisnis (saldo kurang, penerima nonaktif) sudah diuji di test lain, tapi semuanya
// terjadi sebelum UPDATE. Test ini membuktikan UPDATE yang sudah berjalan ikut dibatalkan.
func TestWalletMutation_RollbackAfterBalanceUpdate(t *testing.T) {
	tests := []struct {
		name string
		// failType adalah jenis ledger yang INSERT-nya digagalkan trigger.
		failType string
		run      func(t *testing.T, repo *postgres.WalletRepository, budi, sari domain.Wallet) error
	}{
		{
			// transfer_in ditulis setelah kedua UPDATE dan setelah baris transfer_out.
			name:     "transfer fails on the last ledger row",
			failType: "transfer_in",
			run: func(t *testing.T, repo *postgres.WalletRepository, budi, sari domain.Wallet) error {
				_, err := repo.Transfer(t.Context(), domain.TransferRequest{
					SenderUserID: budi.UserID, RecipientWalletID: sari.ID, Amount: 3_000, ReferenceID: uuid.New(),
				})
				return err
			},
		},
		{
			name:     "simulated topup fails on its ledger row",
			failType: "topup_simulated",
			run: func(t *testing.T, repo *postgres.WalletRepository, budi, _ domain.Wallet) error {
				_, err := repo.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{
					UserID: budi.UserID, Amount: 1_000_000, ReferenceID: uuid.New(),
				})
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testdb.New(t)
			repo := postgres.NewWalletRepository(pool)
			budi := walletWithBalance(t, pool, "budi@example.com", 10_000) // Rp100,00
			sari := walletWithBalance(t, pool, "sari@example.com", 0)
			updatedBefore := queryString(t, pool, "SELECT string_agg(updated_at::text, ',' ORDER BY id) FROM wallets")
			failLedgerInserts(t, pool, tt.failType)

			err := tt.run(t, repo, budi, sari)

			// Error database biasa (P0001 dari trigger), bukan penolakan aturan bisnis.
			assertPgError(t, err, "P0001", "")
			if errors.Is(err, domain.ErrInsufficientBalance) || errors.Is(err, domain.ErrReferenceReused) {
				t.Errorf("err = %v, want a database error, not a business rule", err)
			}
			assertBalance(t, pool, budi.ID, "100.00")
			assertBalance(t, pool, sari.ID, "0.00")
			if n := countRows(t, pool, "transactions"); n != 0 {
				t.Errorf("transactions has %d rows, want 0 (transfer_out must roll back too)", n)
			}
			if got := queryString(t, pool, "SELECT string_agg(updated_at::text, ',' ORDER BY id) FROM wallets"); got != updatedBefore {
				t.Errorf("wallets.updated_at changed to %s, want %s", got, updatedBefore)
			}
		})
	}
}

// Rekonsiliasi: banyak transfer ke segala arah dan top-up berjalan bersamaan di empat wallet.
// Setelah semuanya selesai, setiap rupiah harus bisa dijelaskan oleh ledger: tidak ada uang yang
// tercipta, hilang, atau tercatat setengah.
func TestWalletLedger_ReconcilesUnderMixedLoad(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)

	const (
		walletCount = 4
		ops         = 200
		seed        = domain.Money(100_000) // Rp1.000,00 per wallet, lewat top-up supaya ledger lengkap sejak nol
	)
	wallets := make([]domain.Wallet, walletCount)
	for i := range wallets {
		wallets[i] = walletWithBalance(t, pool, fmt.Sprintf("user%d@example.com", i), 0)
		if _, err := repo.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{
			UserID: wallets[i].UserID, Amount: seed, ReferenceID: uuid.New(),
		}); err != nil {
			t.Fatalf("seed wallet %d: %v", i, err)
		}
	}

	// Rencana dibuat sebelum goroutine jalan (seed tetap): isinya sama setiap run, yang berubah
	// hanya urutan operasi mendapat gembok.
	type op struct {
		topup    bool
		from, to int
		amount   domain.Money
	}
	rng := rand.New(rand.NewPCG(17, 18))
	plan := make([]op, ops)
	for i := range plan {
		from := rng.IntN(walletCount)
		if rng.IntN(4) == 0 {
			plan[i] = op{topup: true, from: from, amount: domain.Money(100 + rng.IntN(50_000))}
			continue
		}
		to := (from + 1 + rng.IntN(walletCount-1)) % walletCount // selalu wallet lain
		plan[i] = op{from: from, to: to, amount: domain.Money(100 + rng.IntN(60_000))}
	}

	errs := concurrently(t, pool, ops, func(i int) error {
		p := plan[i]
		if p.topup {
			_, err := repo.SimulatedTopup(t.Context(), domain.SimulatedTopupRequest{
				UserID: wallets[p.from].UserID, Amount: p.amount, ReferenceID: uuid.New(),
			})
			return err
		}
		_, err := repo.Transfer(t.Context(), domain.TransferRequest{
			SenderUserID: wallets[p.from].UserID, RecipientWalletID: wallets[p.to].ID, Amount: p.amount, ReferenceID: uuid.New(),
		})
		return err
	})

	// Satu-satunya penolakan yang wajar adalah saldo kurang. Deadlock (40P01) atau error lain = gagal.
	var topups, transfers, insufficient int
	minted := seed * walletCount
	for i, err := range errs {
		switch {
		case err == nil && plan[i].topup:
			topups++
			minted += plan[i].amount
		case err == nil:
			transfers++
		case errors.Is(err, domain.ErrInsufficientBalance) && !plan[i].topup:
			insufficient++
		default:
			t.Errorf("op %d (%+v): unexpected error %v", i, plan[i], err)
		}
	}
	t.Logf("topups %d, transfers %d, insufficient balance %d", topups, transfers, insufficient)
	if transfers == 0 {
		t.Fatal("no transfer succeeded, so the test proves nothing")
	}

	// 1. Uang tidak tercipta atau hilang: total saldo = total yang masuk lewat top-up.
	var total domain.Money
	for _, w := range wallets {
		total += centsOf(t, pool, "SELECT (balance * 100)::bigint FROM wallets WHERE id = $1", w.ID)
	}
	if total != minted {
		t.Errorf("sum of balances = %s, want %s (seed + successful top-ups)", total, minted)
	}

	// 2. Setiap saldo = Σ kredit − Σ debit di ledger wallet itu. Arah dibaca lewat domain.IsCredit,
	//    bukan daftar jenis yang ditulis ulang di test.
	for i, w := range wallets {
		rows, err := pool.Query(t.Context(), "SELECT type, (amount * 100)::bigint FROM transactions WHERE wallet_id = $1", w.ID)
		if err != nil {
			t.Fatalf("read ledger of wallet %d: %v", i, err)
		}
		var fromLedger domain.Money
		for rows.Next() {
			var typ string
			var amount int64
			if err := rows.Scan(&typ, &amount); err != nil {
				t.Fatalf("scan ledger row: %v", err)
			}
			if domain.TransactionType(typ).IsCredit() {
				fromLedger += domain.Money(amount)
			} else {
				fromLedger -= domain.Money(amount)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("read ledger of wallet %d: %v", i, err)
		}
		balance := centsOf(t, pool, "SELECT (balance * 100)::bigint FROM wallets WHERE id = $1", w.ID)
		if balance != fromLedger {
			t.Errorf("wallet %d balance = %s, ledger says %s", i, balance, fromLedger)
		}
	}

	// 3. Tidak ada transfer yang tercatat setengah: setiap reference transfer punya tepat dua baris,
	//    satu transfer_out dan satu transfer_in, dengan nominal sama.
	broken := queryString(t, pool, `
		SELECT count(*)::text FROM (
			SELECT reference_id FROM transactions
			WHERE type IN ('transfer_out', 'transfer_in')
			GROUP BY reference_id
			HAVING count(*) <> 2 OR count(DISTINCT type) <> 2 OR count(DISTINCT amount) <> 1
		) AS half`)
	if broken != "0" {
		t.Errorf("%s transfers are recorded incompletely", broken)
	}

	// 4. Jumlah baris = seed + top-up sukses + 2 × transfer sukses: operasi yang ditolak tidak meninggalkan jejak.
	if got, want := countRows(t, pool, "transactions"), walletCount+topups+2*transfers; got != want {
		t.Errorf("transactions has %d rows, want %d", got, want)
	}
}

// failLedgerInserts memasang trigger yang menggagalkan INSERT baris ledger berjenis typ saja,
// supaya langkah sebelumnya di transaction yang sama (UPDATE saldo, baris ledger lain) sempat berjalan.
func failLedgerInserts(t *testing.T, pool *pgxpool.Pool, typ string) {
	t.Helper()
	exec(t, pool, `
		CREATE FUNCTION fail_ledger_insert() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'forced ledger failure'; END $$`)
	exec(t, pool, fmt.Sprintf(`
		CREATE TRIGGER fail_ledger_insert BEFORE INSERT ON transactions
		FOR EACH ROW WHEN (NEW.type = '%s') EXECUTE FUNCTION fail_ledger_insert()`, typ))
}

func centsOf(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) domain.Money {
	t.Helper()
	var cents int64
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&cents); err != nil {
		t.Fatalf("query cents: %v", err)
	}
	return domain.Money(cents)
}
