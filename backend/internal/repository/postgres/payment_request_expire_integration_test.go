//go:build integration

package postgres_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Hanya invoice pending yang sudah kedaluwarsa pada now yang ditandai; batasnya inklusif
// (expires_at == now sudah kedaluwarsa, sama dengan IsExpired), dan putaran ulang tidak
// mengubah apa pun.
func TestExpireDuePaymentRequests(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	walletID, merchantID := ledgerOwners(t, pool)

	a := newInvoice(t, repo, merchantID, 10*time.Minute)
	b := newInvoice(t, repo, merchantID, 20*time.Minute)
	c := newInvoice(t, repo, merchantID, 30*time.Minute)
	paid := newInvoice(t, repo, merchantID, 10*time.Minute)
	markPaid(t, pool, paid.ID, walletID)

	n, err := repo.ExpireDuePaymentRequests(t.Context(), b.ExpiresAt, 10)
	if err != nil {
		t.Fatalf("ExpireDuePaymentRequests: %v", err)
	}
	if n != 2 {
		t.Errorf("expired = %d, want 2 (a and b)", n)
	}
	for _, inv := range []domain.PaymentRequest{a, b} {
		status, updatedAt := invoiceState(t, pool, inv.ID)
		if status != domain.PaymentRequestExpired {
			t.Errorf("invoice %s status = %s, want expired", inv.ID, status)
		}
		if !updatedAt.After(inv.UpdatedAt) {
			t.Errorf("invoice %s updated_at = %v, want after %v", inv.ID, updatedAt, inv.UpdatedAt)
		}
	}
	if status, _ := invoiceState(t, pool, c.ID); status != domain.PaymentRequestPending {
		t.Errorf("invoice c status = %s, want pending (not due yet)", status)
	}
	if status, _ := invoiceState(t, pool, paid.ID); status != domain.PaymentRequestPaid {
		t.Errorf("paid invoice status = %s, want paid", status)
	}

	// Satu mikrodetik sebelum batas: belum kedaluwarsa. Tepat di batas: kedaluwarsa.
	for _, tc := range []struct {
		now  time.Time
		want int
	}{
		{c.ExpiresAt.Add(-time.Microsecond), 0},
		{c.ExpiresAt, 1},
		{c.ExpiresAt, 0}, // putaran ulang: tidak ada yang tersisa
	} {
		n, err := repo.ExpireDuePaymentRequests(t.Context(), tc.now, 10)
		if err != nil {
			t.Fatalf("ExpireDuePaymentRequests(%v): %v", tc.now, err)
		}
		if n != tc.want {
			t.Errorf("ExpireDuePaymentRequests(%v) = %d, want %d", tc.now, n, tc.want)
		}
	}
	if status, _ := invoiceState(t, pool, paid.ID); status != domain.PaymentRequestPaid {
		t.Errorf("paid invoice status = %s, want paid", status)
	}
}

// Batch dipilih dari yang paling lama kedaluwarsa, bukan urutan dibuat. Pool memakai seq scan
// supaya urutan tidak kebetulan benar karena index parsial expires_at sudah terurut.
func TestExpireDuePaymentRequests_OldestFirst(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(withoutIndexScans(t, pool))
	_, merchantID := ledgerOwners(t, pool)

	first := newInvoice(t, repo, merchantID, 30*time.Minute)
	second := newInvoice(t, repo, merchantID, 10*time.Minute)
	third := newInvoice(t, repo, merchantID, 20*time.Minute)
	now := first.ExpiresAt.Add(time.Hour)

	for _, want := range []domain.PaymentRequest{second, third, first} {
		n, err := repo.ExpireDuePaymentRequests(t.Context(), now, 1)
		if err != nil {
			t.Fatalf("ExpireDuePaymentRequests: %v", err)
		}
		if n != 1 {
			t.Fatalf("expired = %d, want 1", n)
		}
		if status, _ := invoiceState(t, pool, want.ID); status != domain.PaymentRequestExpired {
			t.Fatalf("invoice expiring at %v status = %s, want expired before later ones", want.ExpiresAt, status)
		}
	}
}

// Invoice yang sudah final (paid, expired) tidak memakan jatah batch walau expires_at-nya paling
// lama; tanpa itu batch bisa berisi invoice final saja, putaran berhenti karena batch tidak
// penuh, dan invoice pending yang kedaluwarsa tidak pernah ditandai.
func TestExpireDuePaymentRequests_FinalInvoicesDoNotFillBatch(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	walletID, merchantID := ledgerOwners(t, pool)

	paid := newInvoice(t, repo, merchantID, 5*time.Minute)
	markPaid(t, pool, paid.ID, walletID)
	pending := newInvoice(t, repo, merchantID, 10*time.Minute)
	now := pending.ExpiresAt.Add(time.Minute)

	n, err := repo.ExpireDuePaymentRequests(t.Context(), now, 1)
	if err != nil {
		t.Fatalf("ExpireDuePaymentRequests: %v", err)
	}
	if n != 1 {
		t.Errorf("expired = %d, want 1", n)
	}
	if status, _ := invoiceState(t, pool, pending.ID); status != domain.PaymentRequestExpired {
		t.Errorf("pending invoice status = %s, want expired", status)
	}
	if status, _ := invoiceState(t, pool, paid.ID); status != domain.PaymentRequestPaid {
		t.Errorf("paid invoice status = %s, want paid", status)
	}
}

// Invoice yang sedang dikunci transaction lain (checkout T2.4) dilewati, bukan ditunggu, lalu
// ditandai di putaran setelah lock dilepas.
func TestExpireDuePaymentRequests_SkipsLockedRows(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	_, merchantID := ledgerOwners(t, pool)

	free := newInvoice(t, repo, merchantID, 10*time.Minute)
	locked := newInvoice(t, repo, merchantID, 10*time.Minute)
	now := locked.ExpiresAt.Add(time.Minute)

	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM payment_requests WHERE id = $1 FOR NO KEY UPDATE", locked.ID); err != nil {
		t.Fatalf("lock invoice: %v", err)
	}

	// Tanpa SKIP LOCKED statement ini menunggu sampai tx selesai, jadi timeout menghentikannya.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	n, err := repo.ExpireDuePaymentRequests(ctx, now, 10)
	if err != nil {
		t.Fatalf("ExpireDuePaymentRequests while locked: %v", err)
	}
	if n != 1 {
		t.Errorf("expired while locked = %d, want 1", n)
	}
	if status, _ := invoiceState(t, pool, free.ID); status != domain.PaymentRequestExpired {
		t.Errorf("free invoice status = %s, want expired", status)
	}
	if status, _ := invoiceState(t, pool, locked.ID); status != domain.PaymentRequestPending {
		t.Errorf("locked invoice status = %s, want pending", status)
	}

	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	n, err = repo.ExpireDuePaymentRequests(t.Context(), now, 10)
	if err != nil {
		t.Fatalf("ExpireDuePaymentRequests after unlock: %v", err)
	}
	if n != 1 {
		t.Errorf("expired after unlock = %d, want 1", n)
	}
	if status, _ := invoiceState(t, pool, locked.ID); status != domain.PaymentRequestExpired {
		t.Errorf("previously locked invoice status = %s, want expired", status)
	}
}

// Limit tidak sah adalah bug pemanggil: ditolak sebelum query, tanpa mengubah invoice.
func TestExpireDuePaymentRequests_InvalidLimit(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	_, merchantID := ledgerOwners(t, pool)
	due := newInvoice(t, repo, merchantID, 10*time.Minute)

	for _, limit := range []int{0, -1, math.MaxInt32 + 1} {
		if _, err := repo.ExpireDuePaymentRequests(t.Context(), due.ExpiresAt, limit); err == nil {
			t.Errorf("limit %d: err = nil, want an error", limit)
		}
	}
	if status, _ := invoiceState(t, pool, due.ID); status != domain.PaymentRequestPending {
		t.Errorf("status = %s, want pending", status)
	}
}

func TestExpireDuePaymentRequests_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	pool.Close()

	if _, err := repo.ExpireDuePaymentRequests(t.Context(), time.Now(), 10); err == nil {
		t.Error("err = nil, want a database error")
	}
}

// newInvoice membuat invoice pending lewat repository dengan masa berlaku ttl.
func newInvoice(t *testing.T, repo *postgres.PaymentRequestRepository, merchantID uuid.UUID, ttl time.Duration) domain.PaymentRequest {
	t.Helper()
	invoice, err := repo.CreatePaymentRequest(t.Context(), domain.PaymentRequestDraft{
		MerchantID:  merchantID,
		Amount:      1_000_000,
		CallbackURL: "https://toko.example/webhook",
		TTL:         ttl,
	})
	if err != nil {
		t.Fatalf("create payment request: %v", err)
	}
	return invoice
}

// markPaid menandai invoice paid oleh pemilik wallet lewat SQL langsung, tanpa memindahkan saldo:
// cukup untuk test yang hanya butuh status paid (scanner, halaman bayar).
func markPaid(t *testing.T, pool *pgxpool.Pool, invoiceID, walletID uuid.UUID) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		UPDATE payment_requests
		SET status = 'paid', paid_at = now(),
		    paid_by_user_id = (SELECT user_id FROM wallets WHERE id = $2)
		WHERE id = $1`, invoiceID, walletID)
	if err != nil {
		t.Fatalf("mark invoice paid: %v", err)
	}
}

// invoiceState membaca status dan updated_at invoice langsung dari tabel.
func invoiceState(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) (domain.PaymentRequestStatus, time.Time) {
	t.Helper()
	var status string
	var updatedAt time.Time
	err := pool.QueryRow(t.Context(), "SELECT status, updated_at FROM payment_requests WHERE id = $1", id).Scan(&status, &updatedAt)
	if err != nil {
		t.Fatalf("read invoice %s: %v", id, err)
	}
	return domain.PaymentRequestStatus(status), updatedAt
}

// withoutIndexScans membuat pool kedua ke database yang sama dengan index scan dimatikan, supaya
// urutan hasil hanya ditentukan ORDER BY.
func withoutIndexScans(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config()
	cfg.ConnConfig.RuntimeParams["enable_indexscan"] = "off"
	cfg.ConnConfig.RuntimeParams["enable_indexonlyscan"] = "off"
	cfg.ConnConfig.RuntimeParams["enable_bitmapscan"] = "off"
	seq, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open pool without index scans: %v", err)
	}
	t.Cleanup(seq.Close)
	return seq
}
