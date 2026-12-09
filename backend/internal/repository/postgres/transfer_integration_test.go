//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTransfer(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 10_000_000) // Rp100.000,00
	sari := walletWithBalance(t, pool, "sari@example.com", 5_000)      // Rp50,00
	req := domain.TransferRequest{
		SenderUserID:      budi.UserID,
		RecipientWalletID: sari.ID,
		Amount:            2_500_050, // Rp25.000,50
		ReferenceID:       uuid.New(),
	}

	got, err := repo.Transfer(t.Context(), req)
	if err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	if got.ReferenceID != req.ReferenceID || got.SenderWalletID != budi.ID || got.RecipientWalletID != sari.ID ||
		got.Amount != req.Amount || got.SenderBalanceAfter != 7_499_950 {
		t.Errorf("transfer = %+v, want Budi → Sari Rp25.000,50 leaving Budi Rp74.999,50", got)
	}
	assertUTC(t, got.CreatedAt)

	assertBalance(t, pool, budi.ID, "74999.50")
	assertBalance(t, pool, sari.ID, "25050.50")
	assertLedger(t, pool, req.ReferenceID, []ledgerRow{
		{sari.ID, "transfer_in", "25000.50", "25050.50"},
		{budi.ID, "transfer_out", "25000.50", "74999.50"},
	})
	// Tidak ada trigger untuk updated_at, jadi kolom ini hanya berubah bila diisi query.
	for _, w := range []domain.Wallet{budi, sari} {
		if !queryBool(t, pool, "SELECT updated_at > created_at FROM wallets WHERE id = $1", w.ID) {
			t.Errorf("wallet %s updated_at was not set", w.ID)
		}
	}
}

func TestTransfer_WholeBalance(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 10_000)
	sari := walletWithBalance(t, pool, "sari@example.com", 0)

	got, err := repo.Transfer(t.Context(), domain.TransferRequest{
		SenderUserID: budi.UserID, RecipientWalletID: sari.ID, Amount: 10_000, ReferenceID: uuid.New(),
	})
	if err != nil || got.SenderBalanceAfter != 0 {
		t.Fatalf("Transfer = %+v, %v; want sender balance 0", got, err)
	}
	assertBalance(t, pool, budi.ID, "0.00")
	assertBalance(t, pool, sari.ID, "100.00")
}

// Setiap penolakan membatalkan seluruh transaction: saldo kedua wallet dan ledger tidak berubah.
func TestTransfer_Rejected(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, pool *pgxpool.Pool, req *domain.TransferRequest)
		wantErr error
	}{
		{
			name:    "insufficient balance",
			prepare: func(_ *testing.T, _ *pgxpool.Pool, req *domain.TransferRequest) { req.Amount = 10_001 },
			wantErr: domain.ErrInsufficientBalance,
		},
		{
			name:    "zero amount",
			prepare: func(_ *testing.T, _ *pgxpool.Pool, req *domain.TransferRequest) { req.Amount = 0 },
			wantErr: domain.ErrInvalidAmount,
		},
		{
			name: "own wallet",
			prepare: func(t *testing.T, pool *pgxpool.Pool, req *domain.TransferRequest) {
				req.RecipientWalletID = walletOf(t, pool, req.SenderUserID).ID
			},
			wantErr: domain.ErrSelfTransfer,
		},
		{
			name:    "unknown recipient wallet",
			prepare: func(_ *testing.T, _ *pgxpool.Pool, req *domain.TransferRequest) { req.RecipientWalletID = uuid.New() },
			wantErr: domain.ErrRecipientNotFound,
		},
		{
			name: "inactive recipient",
			prepare: func(t *testing.T, pool *pgxpool.Pool, req *domain.TransferRequest) {
				exec(t, pool, "UPDATE users SET is_active = false WHERE id = (SELECT user_id FROM wallets WHERE id = $1)",
					req.RecipientWalletID)
			},
			wantErr: domain.ErrRecipientNotFound,
		},
		{
			name: "inactive sender",
			prepare: func(t *testing.T, pool *pgxpool.Pool, req *domain.TransferRequest) {
				exec(t, pool, "UPDATE users SET is_active = false WHERE id = $1", req.SenderUserID)
			},
			wantErr: domain.ErrUserInactive,
		},
		{
			name: "sender without wallet",
			prepare: func(t *testing.T, pool *pgxpool.Pool, req *domain.TransferRequest) {
				merchant, _, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
					t.Context(), "toko@example.com", "hash", newMerchant("key"))
				if err != nil {
					t.Fatalf("CreateUserWithMerchant: %v", err)
				}
				req.SenderUserID = merchant.ID
			},
			wantErr: domain.ErrWalletNotFound,
		},
		{
			// Pengirim sudah dikurangi di memori saat penambahan penerima gagal; ROLLBACK membatalkannya.
			name: "recipient balance limit",
			prepare: func(t *testing.T, pool *pgxpool.Pool, req *domain.TransferRequest) {
				exec(t, pool, "UPDATE wallets SET balance = $2::numeric * 0.01 WHERE id = $1",
					req.RecipientWalletID, int64(domain.MaxMoney-1))
			},
			wantErr: domain.ErrBalanceLimitExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testdb.New(t)
			repo := postgres.NewWalletRepository(pool)
			budi := walletWithBalance(t, pool, "budi@example.com", 10_000)
			sari := walletWithBalance(t, pool, "sari@example.com", 0)
			req := domain.TransferRequest{
				SenderUserID: budi.UserID, RecipientWalletID: sari.ID, Amount: 100, ReferenceID: uuid.New(),
			}
			tt.prepare(t, pool, &req)
			sariBefore := queryString(t, pool, "SELECT balance::text FROM wallets WHERE id = $1", sari.ID)

			got, err := repo.Transfer(t.Context(), req)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if got != (domain.Transfer{}) {
				t.Errorf("transfer = %+v, want zero value", got)
			}
			assertBalance(t, pool, budi.ID, "100.00")
			assertBalance(t, pool, sari.ID, sariBefore)
			if n := countRows(t, pool, "transactions"); n != 0 {
				t.Errorf("transactions has %d rows, want 0", n)
			}
		})
	}
}

// Backstop idempotency: ReferenceID yang sama tidak pernah memindahkan saldo dua kali,
// walau catatan Redis sudah hilang dan request sampai ke database lagi.
func TestTransfer_SameReference(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 10_000)
	sari := walletWithBalance(t, pool, "sari@example.com", 0)
	andi := walletWithBalance(t, pool, "andi@example.com", 0)
	req := domain.TransferRequest{
		SenderUserID: budi.UserID, RecipientWalletID: sari.ID, Amount: 2_500, ReferenceID: uuid.New(),
	}
	first, err := repo.Transfer(t.Context(), req)
	if err != nil {
		t.Fatalf("first Transfer: %v", err)
	}

	// Isi sama: hasil pertama dikembalikan lagi, termasuk saldo pengirim saat itu.
	again, err := repo.Transfer(t.Context(), req)
	if err != nil || again != first {
		t.Errorf("repeated Transfer = %+v, %v; want %+v", again, err, first)
	}

	// Isi beda dengan ReferenceID sama ditolak, bukan dijalankan sebagai transfer baru.
	otherAmount, otherRecipient := req, req
	otherAmount.Amount = 3_000
	otherRecipient.RecipientWalletID = andi.ID
	for name, r := range map[string]domain.TransferRequest{"amount": otherAmount, "recipient": otherRecipient} {
		if _, err := repo.Transfer(t.Context(), r); !errors.Is(err, domain.ErrReferenceReused) {
			t.Errorf("different %s: err = %v, want ErrReferenceReused", name, err)
		}
	}

	assertBalance(t, pool, budi.ID, "75.00")
	assertBalance(t, pool, sari.ID, "25.00")
	assertBalance(t, pool, andi.ID, "0.00")
	if n := countRows(t, pool, "transactions"); n != 2 {
		t.Errorf("transactions has %d rows, want 2", n)
	}
}

// Transfer bolak-balik A→B dan B→A secara bersamaan. Bila gembok tidak diambil dengan urutan
// yang sama, PostgreSQL mendeteksi deadlock dan membatalkan salah satunya (SQLSTATE 40P01).
func TestTransfer_OppositeDirectionsDoNotDeadlock(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 100_000)
	sari := walletWithBalance(t, pool, "sari@example.com", 100_000)

	const n = 20
	errs := concurrently(t, pool, n, func(i int) error {
		from, to := budi, sari
		if i%2 == 1 {
			from, to = sari, budi
		}
		_, err := repo.Transfer(t.Context(), domain.TransferRequest{
			SenderUserID: from.UserID, RecipientWalletID: to.ID, Amount: 100, ReferenceID: uuid.New(),
		})
		return err
	})
	for i, err := range errs {
		if err != nil {
			t.Errorf("transfer %d: %v", i, err)
		}
	}

	// Jumlah bolak-balik sama, jadi kedua saldo kembali seperti semula.
	assertBalance(t, pool, budi.ID, "1000.00")
	assertBalance(t, pool, sari.ID, "1000.00")
	if got := countRows(t, pool, "transactions"); got != 2*n {
		t.Errorf("transactions has %d rows, want %d", got, 2*n)
	}
}

// Aturan urutan lock (CLAUDE.md no. 3): wallet dengan UUID lebih kecil dikunci lebih dulu, siapa pun
// pengirimnya. Test deadlock di atas tidak cukup, karena urutan terbalik pun (selalu UUID terbesar
// dulu) tetap konsisten sehingga tidak deadlock. Jadi urutannya diperiksa langsung: wallet besar
// ditahan transaction lain, transfer menunggu, dan saat itu wallet kecil harus sudah dipegangnya.
func TestTransfer_LocksSmallerWalletFirst(t *testing.T) {
	tests := []struct {
		name            string
		senderIsSmaller bool
	}{
		{"sender has the smaller id", true},
		{"recipient has the smaller id", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := testdb.New(t)
			repo := postgres.NewWalletRepository(pool)
			smaller := walletWithBalance(t, pool, "budi@example.com", 10_000) // Rp100,00
			larger := walletWithBalance(t, pool, "sari@example.com", 10_000)
			if bytes.Compare(larger.ID[:], smaller.ID[:]) < 0 {
				smaller, larger = larger, smaller
			}
			sender, recipient := larger, smaller
			if tt.senderIsSmaller {
				sender, recipient = smaller, larger
			}

			holder, err := pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("begin holder: %v", err)
			}
			defer func() { _ = holder.Rollback(context.Background()) }()
			if _, err := holder.Exec(t.Context(), "SELECT id FROM wallets WHERE id = $1 FOR NO KEY UPDATE", larger.ID); err != nil {
				t.Fatalf("lock larger wallet: %v", err)
			}

			done := make(chan error, 1)
			go func() {
				_, err := repo.Transfer(t.Context(), domain.TransferRequest{
					SenderUserID: sender.UserID, RecipientWalletID: recipient.ID, Amount: 1_000, ReferenceID: uuid.New(),
				})
				done <- err
			}()
			if !waitForLockWaiters(t, pool, 1) {
				t.Fatal("transfer did not wait for the larger wallet")
			}

			// NOWAIT langsung gagal (55P03) bila barisnya sedang dikunci. Bila berhasil, transfer
			// menunggu wallet besar tanpa memegang wallet kecil: urutannya terbalik.
			probe, err := pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("begin probe: %v", err)
			}
			_, err = probe.Exec(t.Context(), "SELECT id FROM wallets WHERE id = $1 FOR NO KEY UPDATE NOWAIT", smaller.ID)
			_ = probe.Rollback(context.Background())
			assertPgError(t, err, "55P03", "")

			if err := holder.Rollback(t.Context()); err != nil {
				t.Fatalf("release larger wallet: %v", err)
			}
			if err := <-done; err != nil {
				t.Fatalf("transfer: %v", err)
			}
			assertBalance(t, pool, sender.ID, "90.00")
			assertBalance(t, pool, recipient.ID, "110.00")
		})
	}
}

// Banyak transfer bersamaan dari saldo yang hanya cukup untuk sebagian. Tanpa gembok baris, beberapa
// transaction membaca saldo lama yang sama lalu saling menimpa (lost update): lebih banyak transfer
// yang lolos daripada uang yang ada, dan saldo penerima tidak cocok dengan saldo pengirim.
func TestTransfer_ConcurrentFromSameBalance(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 7_000) // Rp70,00: cukup untuk 7 transfer
	sari := walletWithBalance(t, pool, "sari@example.com", 0)

	const n = 10 // 10 × Rp10,00
	errs := concurrently(t, pool, n, func(int) error {
		_, err := repo.Transfer(t.Context(), domain.TransferRequest{
			SenderUserID: budi.UserID, RecipientWalletID: sari.ID, Amount: 1_000, ReferenceID: uuid.New(),
		})
		return err
	})

	var succeeded, insufficient int
	for i, err := range errs {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, domain.ErrInsufficientBalance):
			insufficient++
		default:
			t.Errorf("transfer %d: %v", i, err)
		}
	}
	if succeeded != 7 || insufficient != 3 {
		t.Errorf("succeeded %d, insufficient balance %d; want 7 and 3", succeeded, insufficient)
	}

	assertBalance(t, pool, budi.ID, "0.00")
	assertBalance(t, pool, sari.ID, "70.00")
	// Setiap transfer yang lolos melihat saldo hasil transfer sebelumnya, jadi balance_after tidak
	// pernah kembar. Dibandingkan urut dari terkecil, karena urutan selesainya tidak bisa ditebak.
	assertBalancesAfter(t, pool, budi.ID, "transfer_out",
		"0.00", "10.00", "20.00", "30.00", "40.00", "50.00", "60.00")
	assertBalancesAfter(t, pool, sari.ID, "transfer_in",
		"10.00", "20.00", "30.00", "40.00", "50.00", "60.00", "70.00")
}

// Database yang tidak bisa dihubungi tidak boleh menyamar jadi penolakan aturan bisnis.
func TestTransfer_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	pool.Close()

	_, err := repo.Transfer(t.Context(), domain.TransferRequest{
		SenderUserID: uuid.New(), RecipientWalletID: uuid.New(), Amount: 100, ReferenceID: uuid.New(),
	})
	if err == nil || errors.Is(err, domain.ErrWalletNotFound) || errors.Is(err, domain.ErrRecipientNotFound) {
		t.Errorf("err = %v, want a database error", err)
	}
}

// walletWithBalance membuat user baru dan mengisi saldo wallet-nya langsung lewat SQL.
// Sen diubah ke rupiah dengan * 0.01, bukan / 100: skala hasil pembagian numeric dipilih
// PostgreSQL sendiri, dan untuk saldo mendekati MaxMoney pecahan sennya dibulatkan hilang.
func walletWithBalance(t *testing.T, pool *pgxpool.Pool, email string, balance domain.Money) domain.Wallet {
	t.Helper()
	user := createUser(t, pool, email)
	exec(t, pool, "UPDATE wallets SET balance = $2::numeric * 0.01 WHERE user_id = $1", user.ID, int64(balance))
	return walletOf(t, pool, user.ID)
}

func walletOf(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID) domain.Wallet {
	t.Helper()
	w, err := postgres.NewWalletRepository(pool).GetWalletByUserID(t.Context(), userID)
	if err != nil {
		t.Fatalf("get wallet: %v", err)
	}
	return w
}

func assertBalance(t *testing.T, pool *pgxpool.Pool, walletID uuid.UUID, want string) {
	t.Helper()
	if got := queryString(t, pool, "SELECT balance::text FROM wallets WHERE id = $1", walletID); got != want {
		t.Errorf("wallet %s balance = %s, want %s", walletID, got, want)
	}
}

// ledgerRow adalah satu baris transactions, uang dalam teks NUMERIC supaya mudah dibandingkan.
type ledgerRow struct {
	walletID     uuid.UUID
	typ          string
	amount       string
	balanceAfter string
}

func assertLedger(t *testing.T, pool *pgxpool.Pool, referenceID uuid.UUID, want []ledgerRow) {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		SELECT wallet_id, type, amount::text, balance_after::text
		FROM transactions WHERE reference_id = $1 ORDER BY type`, referenceID)
	if err != nil {
		t.Fatalf("query ledger: %v", err)
	}
	defer rows.Close()

	var got []ledgerRow
	for rows.Next() {
		var r ledgerRow
		if err := rows.Scan(&r.walletID, &r.typ, &r.amount, &r.balanceAfter); err != nil {
			t.Fatalf("scan ledger: %v", err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("ledger = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ledger[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// assertBalancesAfter membandingkan semua balance_after milik satu pemilik (wallet atau merchant)
// untuk satu jenis transaksi, urut dari terkecil.
func assertBalancesAfter(t *testing.T, pool *pgxpool.Pool, ownerID uuid.UUID, typ string, want ...string) {
	t.Helper()
	// ORDER BY wajib menyebut t.balance_after: nama tanpa tabel lebih dulu dicocokkan ke kolom hasil
	// SELECT (balance_after::text), sehingga yang diurutkan teks dan "100.00" jatuh sebelum "20.00".
	rows, err := pool.Query(t.Context(), `
		SELECT t.balance_after::text FROM transactions AS t
		WHERE coalesce(t.wallet_id, t.merchant_id) = $1 AND t.type = $2 ORDER BY t.balance_after`, ownerID, typ)
	if err != nil {
		t.Fatalf("query balance_after: %v", err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("read balance_after: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s balance_after of %s = %v, want %v", typ, ownerID, got, want)
	}
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func queryBool(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) bool {
	t.Helper()
	var b bool
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&b); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return b
}
