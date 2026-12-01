//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// TokoKopi menekan refund invoice A dari sepuluh tab bersamaan, masing-masing dengan
// Idempotency-Key sendiri: lock invoice membuat mereka antre, tepat satu yang me-refund, sisanya
// membaca invoice yang sudah refunded.
func TestRefundPayment_ConcurrentRefundsOfOneInvoice(t *testing.T) {
	f := newRefundFixture(t)
	const n = 10

	errs := concurrently(t, f.pool, n, func(int) error {
		_, err := f.refunds.RefundPayment(t.Context(), f.request())
		return err
	})

	succeeded := 0
	for i, err := range errs {
		switch {
		case err == nil:
			succeeded++
		case !errors.Is(err, domain.ErrPaymentRequestAlreadyRefunded):
			t.Errorf("tab %d: err = %v, want ErrPaymentRequestAlreadyRefunded", i, err)
		}
	}
	if succeeded != 1 {
		t.Errorf("%d refunds succeeded, want 1", succeeded)
	}
	assertBalance(t, f.pool, f.budi.ID, "25000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "0.00")
	assertRowCounts(t, f.pool, map[string]int{"refunds": 1, "transactions": 4, "webhook_logs": 2})
}

// Response refund hilang dan TokoKopi mengirim ulang sepuluh kali bersamaan dengan key yang sama
// (catatan Redis sudah hilang): semuanya mendapat refund yang sama, uang berpindah sekali.
func TestRefundPayment_ConcurrentRetriesSameReference(t *testing.T) {
	f := newRefundFixture(t)
	const n = 10
	req := f.request()
	results := make([]domain.Refund, n)

	errs := concurrently(t, f.pool, n, func(i int) error {
		var err error
		results[i], err = f.refunds.RefundPayment(t.Context(), req)
		return err
	})

	for i, err := range errs {
		if err != nil {
			t.Fatalf("retry %d: %v", i, err)
		}
		if !reflect.DeepEqual(results[i], results[0]) {
			t.Errorf("retry %d = %+v\nwant the same refund as retry 0 %+v", i, results[i], results[0])
		}
	}
	if results[0].Status != domain.RefundSucceeded {
		t.Errorf("status = %s, want succeeded", results[0].Status)
	}
	assertBalance(t, f.pool, f.budi.ID, "25000.00")
	assertRowCounts(t, f.pool, map[string]int{"refunds": 1, "transactions": 4, "webhook_logs": 2})
}

// Key yang sama dipakai untuk refund invoice A dan B yang berjalan bersamaan. Keduanya mengunci
// invoice yang berbeda, jadi keduanya lolos backstop sebelum yang lain COMMIT. Saldo TokoKopi
// hanya cukup untuk satu: yang kedua menjadi refund failed tanpa baris ledger, jadi satu-satunya
// penjaga reference-nya UNIQUE refunds.reference_id.
//
// Supaya keduanya pasti melewati backstop lebih dulu, wallet Budi dikunci sampai kedua refund
// tertahan di lock wallet (langkah setelah backstop).
func TestRefundPayment_SameReferenceForTwoInvoicesInFlight(t *testing.T) {
	f := newRefundFixture(t)
	other := f.paidInvoice(t)
	exec(t, f.pool, "UPDATE merchants SET balance = 10000.00 WHERE id = $1", f.merchantID)

	hold, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = hold.Rollback(context.Background()) }()
	if _, err := hold.Exec(t.Context(), "SELECT id FROM wallets WHERE id = $1 FOR NO KEY UPDATE", f.budi.ID); err != nil {
		t.Fatalf("lock wallet: %v", err)
	}

	ref := uuid.New()
	invoices := []uuid.UUID{f.invoice.ID, other.ID}
	type outcome struct {
		refund domain.Refund
		err    error
	}
	done := make(chan outcome, len(invoices))
	for _, id := range invoices {
		go func() {
			req := f.request()
			req.PaymentRequestID, req.ReferenceID = id, ref
			r, err := f.refunds.RefundPayment(t.Context(), req)
			done <- outcome{r, err}
		}()
	}
	if !waitForLockWaiters(t, f.pool, len(invoices)) {
		t.Fatal("refunds did not both wait for the wallet lock")
	}
	if err := hold.Commit(t.Context()); err != nil {
		t.Fatalf("release wallet: %v", err)
	}

	var succeeded, reused int
	for range invoices {
		o := <-done
		switch {
		case o.err == nil && o.refund.Status == domain.RefundSucceeded:
			succeeded++
		case errors.Is(o.err, domain.ErrReferenceReused):
			reused++
		default:
			t.Errorf("refund = %+v, %v; want succeeded or ErrReferenceReused", o.refund, o.err)
		}
	}
	if succeeded != 1 || reused != 1 {
		t.Errorf("succeeded %d, reference reused %d; want 1 and 1", succeeded, reused)
	}
	assertMerchantBalance(t, f.pool, f.merchantID, "0.00")
	assertRowCounts(t, f.pool, map[string]int{"refunds": 1})
}

// TokoKopi (saldo Rp70.000) me-refund sepuluh invoice berbeda @Rp10.000 bersamaan. Lock invoice
// tidak mengantrekan mereka, jadi lock merchant yang menjaga saldo: tepat 7 berhasil, 3 tercatat
// failed, dan saldo tidak pernah negatif.
func TestRefundPayment_ConcurrentInvoicesFromOneMerchant(t *testing.T) {
	f := newRefundFixture(t)
	exec(t, f.pool, "UPDATE wallets SET balance = 200000.00 WHERE id = $1", f.budi.ID)
	const n = 10
	invoices := make([]domain.PaymentRequest, n)
	for i := range invoices {
		invoices[i] = f.paidInvoice(t)
	}
	exec(t, f.pool, "UPDATE merchants SET balance = 70000.00 WHERE id = $1", f.merchantID)
	results := make([]domain.Refund, n)

	errs := concurrently(t, f.pool, n, func(i int) error {
		req := f.request()
		req.PaymentRequestID = invoices[i].ID
		var err error
		results[i], err = f.refunds.RefundPayment(t.Context(), req)
		return err
	})

	failed := 0
	for i, err := range errs {
		if err != nil {
			t.Fatalf("refund %d: %v", i, err)
		}
		if results[i].Status == domain.RefundFailed {
			failed++
			if *results[i].FailureCode != domain.RefundInsufficientMerchantBalance {
				t.Errorf("refund %d failure = %s, want insufficient_merchant_balance", i, *results[i].FailureCode)
			}
		}
	}
	if failed != 3 {
		t.Errorf("%d refunds failed, want 3", failed)
	}
	assertMerchantBalance(t, f.pool, f.merchantID, "0.00")
	// Tiap refund membaca saldo terbaru di bawah lock merchant, jadi balance_after berurutan tanpa
	// nilai kembar (lost update akan membuat dua refund menulis saldo yang sama).
	assertBalancesAfter(t, f.pool, f.merchantID, "refund_out",
		"0.00", "10000.00", "20000.00", "30000.00", "40000.00", "50000.00", "60000.00")
}

// Budi membayar sepuluh invoice baru sementara TokoKopi me-refund sepuluh invoice lama milik Budi,
// semuanya bersamaan. Keduanya mengunci wallet Budi lalu TokoKopi dengan urutan yang sama, jadi
// tidak ada deadlock (40P01): semua berhasil, dan saldo kedua pihak kembali ke angka awal.
func TestRefundPayment_ConcurrentWithCheckout(t *testing.T) {
	f := newRefundFixture(t)
	exec(t, f.pool, "UPDATE wallets SET balance = 300000.00 WHERE id = $1", f.budi.ID)
	const n = 10
	paid := make([]domain.PaymentRequest, n)
	pending := make([]domain.PaymentRequest, n)
	for i := range n {
		paid[i] = f.paidInvoice(t)
		pending[i] = newInvoice(t, f.repo, f.merchantID, 15*time.Minute)
	}
	before := snapshotRefund(t, f)

	errs := concurrently(t, f.pool, 2*n, func(i int) error {
		if i%2 == 0 {
			req := f.request()
			req.PaymentRequestID = paid[i/2].ID
			_, err := f.refunds.RefundPayment(t.Context(), req)
			return err
		}
		req := f.checkoutFixture.request()
		req.PaymentRequestID = pending[i/2].ID
		_, err := f.repo.Checkout(t.Context(), req)
		return err
	})

	for i, err := range errs {
		if err != nil {
			t.Errorf("operation %d: %v", i, err)
		}
	}
	// Sepuluh refund menambah dan sepuluh pembayaran mengurangi jumlah yang sama.
	after := snapshotRefund(t, f)
	if after.budiBalance != before.budiBalance || after.merchantBalance != before.merchantBalance {
		t.Errorf("balances Budi %s → %s, TokoKopi %s → %s; want unchanged",
			before.budiBalance, after.budiBalance, before.merchantBalance, after.merchantBalance)
	}
	assertRowCounts(t, f.pool, map[string]int{"refunds": n})
}
