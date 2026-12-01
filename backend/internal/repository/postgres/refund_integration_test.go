//go:build integration

package postgres_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhookevent"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRefundPayment(t *testing.T) {
	f := newRefundFixture(t)
	merchantBefore := queryTime(t, f.pool, "SELECT updated_at FROM merchants WHERE id = $1", f.merchantID)
	req := f.request()
	req.Reason = new("Stok habis")

	got, err := f.refunds.RefundPayment(t.Context(), req)
	if err != nil {
		t.Fatalf("RefundPayment: %v", err)
	}

	want := domain.Refund{
		ID: got.ID, PaymentRequestID: f.invoice.ID, MerchantID: f.merchantID, Amount: 1_000_000,
		Status: domain.RefundSucceeded, Reason: req.Reason, ReferenceID: req.ReferenceID, CreatedAt: got.CreatedAt,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refund = %+v\nwant %+v", got, want)
	}
	assertUTC(t, got.CreatedAt)

	// Uang kembali dari TokoKopi ke Budi, dua baris ledger dengan reference refund, invoice refunded
	// dengan pembayar yang tetap tercatat.
	assertBalance(t, f.pool, f.budi.ID, "25000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "0.00")
	assertInvoiceLedger(t, f.pool, req.ReferenceID, []invoiceLedgerRow{
		{owner: f.budi.ID, typ: "refund_in", amount: "10000.00", balanceAfter: "25000.00", invoiceID: f.invoice.ID},
		{owner: f.merchantID, typ: "refund_out", amount: "10000.00", balanceAfter: "0.00", invoiceID: f.invoice.ID},
	})
	stored := queryString(t, f.pool, `
		SELECT concat_ws(' ', status, paid_by_user_id, paid_at IS NOT NULL) FROM payment_requests WHERE id = $1`, f.invoice.ID)
	if want := "refunded " + f.budi.UserID.String() + " t"; stored != want {
		t.Errorf("invoice status, payer, paid = %q, want %q", stored, want)
	}
	assertRefundEvent(t, f.pool, got)
	if !queryTime(t, f.pool, "SELECT updated_at FROM merchants WHERE id = $1", f.merchantID).After(merchantBefore) {
		t.Error("merchants.updated_at did not move forward")
	}

	// Retry dengan reference yang sama (catatan Redis hilang): refund yang sama, tanpa uang berpindah
	// lagi dan tanpa event kedua.
	again, err := f.refunds.RefundPayment(t.Context(), req)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !reflect.DeepEqual(again, got) {
		t.Errorf("retry = %+v\nwant the first refund %+v", again, got)
	}
	assertBalance(t, f.pool, f.budi.ID, "25000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "0.00")
	assertRowCounts(t, f.pool, map[string]int{"refunds": 1, "transactions": 4, "webhook_logs": 2})
}

// Saldo merchant kurang: refund dicoba, gagal, dan tetap tercatat bersama event refund.failed,
// tanpa uang berpindah. Retry dengan reference yang sama mendapat kegagalan yang sama walau saldo
// sudah cukup; reference baru mencoba lagi dan berhasil.
func TestRefundPayment_InsufficientMerchantBalance(t *testing.T) {
	f := newRefundFixture(t)
	exec(t, f.pool, "UPDATE merchants SET balance = 9999.99 WHERE id = $1", f.merchantID)
	req := f.request()

	got, err := f.refunds.RefundPayment(t.Context(), req)
	if err != nil {
		t.Fatalf("RefundPayment: %v", err)
	}
	if got.Status != domain.RefundFailed || got.FailureCode == nil || *got.FailureCode != domain.RefundInsufficientMerchantBalance {
		t.Fatalf("refund = %s %v, want failed insufficient_merchant_balance", got.Status, got.FailureCode)
	}
	assertBalance(t, f.pool, f.budi.ID, "15000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "9999.99")
	if status, _ := invoiceState(t, f.pool, f.invoice.ID); status != domain.PaymentRequestPaid {
		t.Errorf("invoice status = %s, want paid", status)
	}
	assertRefundEvent(t, f.pool, got)
	assertRowCounts(t, f.pool, map[string]int{"refunds": 1, "transactions": 2, "webhook_logs": 2})

	exec(t, f.pool, "UPDATE merchants SET balance = 10000.00 WHERE id = $1", f.merchantID)
	again, err := f.refunds.RefundPayment(t.Context(), req)
	if err != nil {
		t.Fatalf("retry with the same reference: %v", err)
	}
	if !reflect.DeepEqual(again, got) {
		t.Errorf("retry = %+v\nwant the failed refund %+v", again, got)
	}

	retry := f.request()
	ok, err := f.refunds.RefundPayment(t.Context(), retry)
	if err != nil || ok.Status != domain.RefundSucceeded {
		t.Fatalf("new reference = %+v, %v; want succeeded", ok, err)
	}
	assertBalance(t, f.pool, f.budi.ID, "25000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "0.00")
	assertRowCounts(t, f.pool, map[string]int{"refunds": 2, "transactions": 4, "webhook_logs": 3})
}

// Saldo pembayar akan melewati MaxMoney: refund gagal tercatat, dan saldo merchant tidak ikut
// berkurang walau debitnya sudah dihitung lebih dulu.
func TestRefundPayment_WalletBalanceLimit(t *testing.T) {
	f := newRefundFixture(t)
	exec(t, f.pool, "UPDATE wallets SET balance = $2::numeric * 0.01 WHERE id = $1", f.budi.ID, int64(domain.MaxMoney))

	got, err := f.refunds.RefundPayment(t.Context(), f.request())
	if err != nil {
		t.Fatalf("RefundPayment: %v", err)
	}
	if got.Status != domain.RefundFailed || got.FailureCode == nil || *got.FailureCode != domain.RefundWalletBalanceLimit {
		t.Fatalf("refund = %s %v, want failed wallet_balance_limit", got.Status, got.FailureCode)
	}
	assertMerchantBalance(t, f.pool, f.merchantID, "10000.00")
	assertRefundEvent(t, f.pool, got)
	assertRowCounts(t, f.pool, map[string]int{"refunds": 1, "transactions": 2})
}

// Pembayar yang sudah dinonaktifkan tetap menerima refund: uangnya memang milik pembayar.
func TestRefundPayment_PayerDisabled(t *testing.T) {
	f := newRefundFixture(t)
	exec(t, f.pool, "UPDATE users SET is_active = false WHERE id = $1", f.budi.UserID)

	got, err := f.refunds.RefundPayment(t.Context(), f.request())
	if err != nil || got.Status != domain.RefundSucceeded {
		t.Fatalf("RefundPayment = %+v, %v; want succeeded", got, err)
	}
	assertBalance(t, f.pool, f.budi.ID, "25000.00")
}

// Setiap penolakan tidak mencatat refund dan membiarkan saldo, ledger, invoice, dan outbox persis
// seperti sebelumnya.
func TestRefundPayment_Rejected(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, f refundFixture, req *domain.RefundRequest)
		wantErr error
	}{
		{"unknown invoice", func(_ *testing.T, _ refundFixture, req *domain.RefundRequest) {
			req.PaymentRequestID = uuid.New()
		}, domain.ErrPaymentRequestNotFound},
		{"invoice of another merchant", func(t *testing.T, f refundFixture, req *domain.RefundRequest) {
			_, other, err := postgres.NewUserRepository(f.pool).CreateUserWithMerchant(t.Context(), "lain@example.com", "hash", newMerchant("b"))
			if err != nil {
				t.Fatalf("create merchant: %v", err)
			}
			req.MerchantID = other.ID
		}, domain.ErrPaymentRequestNotFound},
		{"pending invoice", func(t *testing.T, f refundFixture, req *domain.RefundRequest) {
			req.PaymentRequestID = newInvoice(t, f.repo, f.merchantID, 15*time.Minute).ID
		}, domain.ErrPaymentRequestNotRefundable},
		{"expired invoice", func(t *testing.T, f refundFixture, req *domain.RefundRequest) {
			invoice := newInvoice(t, f.repo, f.merchantID, 15*time.Minute)
			exec(t, f.pool, "UPDATE payment_requests SET status = 'expired' WHERE id = $1", invoice.ID)
			req.PaymentRequestID = invoice.ID
		}, domain.ErrPaymentRequestNotRefundable},
		{"already refunded", func(t *testing.T, f refundFixture, _ *domain.RefundRequest) {
			f.refund(t, f.request())
		}, domain.ErrPaymentRequestAlreadyRefunded},
		{"merchant disabled", func(t *testing.T, f refundFixture, _ *domain.RefundRequest) {
			exec(t, f.pool, "UPDATE users SET is_active = false WHERE id = $1", f.merchantUserID)
		}, domain.ErrMerchantInactive},
		// Idempotency-Key yang sama dipakai untuk invoice lain setelah catatan Redis hilang.
		{"reference of another invoice", func(t *testing.T, f refundFixture, req *domain.RefundRequest) {
			other := f.paidInvoice(t)
			first := f.request()
			first.PaymentRequestID = other.ID
			f.refund(t, first)
			req.ReferenceID = first.ReferenceID
		}, domain.ErrReferenceReused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRefundFixture(t)
			req := f.request()
			tt.prepare(t, f, &req)
			before := snapshotRefund(t, f)

			_, err := f.refunds.RefundPayment(t.Context(), req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("RefundPayment err = %v, want %v", err, tt.wantErr)
			}
			if after := snapshotRefund(t, f); after != before {
				t.Errorf("state changed:\nbefore %+v\nafter  %+v", before, after)
			}
		})
	}
}

// Perpindahan uang, baris refund, dan event outbox ada di satu transaction: kegagalan di langkah
// mana pun membatalkan semuanya, untuk refund yang berhasil maupun yang gagal.
func TestRefundPayment_AllOrNothing(t *testing.T) {
	tests := []struct {
		name            string
		merchantBalance string // kosong = saldo fixture (cukup untuk refund)
		trigger         string
	}{
		// INSERT ledger terakhir gagal setelah kedua saldo diubah dan refund_out ditulis.
		{"refund_in insert fails", "", `
			CREATE TRIGGER fail_refund BEFORE INSERT ON transactions
			FOR EACH ROW WHEN (NEW.type = 'refund_in') EXECUTE FUNCTION fail_refund()`},
		// INSERT outbox gagal: refund yang sudah ditulis ikut batal.
		{"event insert fails", "", `
			CREATE TRIGGER fail_refund BEFORE INSERT ON webhook_logs
			FOR EACH ROW EXECUTE FUNCTION fail_refund()`},
		// COMMIT gagal setelah semuanya ditulis: worker tidak pernah melihat event-nya.
		{"commit fails", "", `
			CREATE CONSTRAINT TRIGGER fail_refund AFTER INSERT ON refunds
			DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW EXECUTE FUNCTION fail_refund()`},
		// Refund gagal pun tidak tercatat tanpa event refund.failed-nya.
		{"failed refund without its event", "9999.99", `
			CREATE TRIGGER fail_refund BEFORE INSERT ON webhook_logs
			FOR EACH ROW EXECUTE FUNCTION fail_refund()`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRefundFixture(t)
			if tt.merchantBalance != "" {
				exec(t, f.pool, "UPDATE merchants SET balance = $2::numeric WHERE id = $1", f.merchantID, tt.merchantBalance)
			}
			exec(t, f.pool, `
				CREATE FUNCTION fail_refund() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION 'forced refund failure'; END $$`)
			exec(t, f.pool, tt.trigger)
			before := snapshotRefund(t, f)

			if _, err := f.refunds.RefundPayment(t.Context(), f.request()); err == nil {
				t.Fatal("RefundPayment err = nil, want the forced failure")
			}
			if after := snapshotRefund(t, f); after != before {
				t.Errorf("state changed:\nbefore %+v\nafter  %+v", before, after)
			}
		})
	}
}

func TestRefundPayment_DatabaseDown(t *testing.T) {
	f := newRefundFixture(t)
	f.pool.Close()

	_, err := f.refunds.RefundPayment(t.Context(), f.request())
	if err == nil || errors.Is(err, domain.ErrPaymentRequestNotFound) {
		t.Errorf("RefundPayment err = %v, want a database error", err)
	}
}

// refundFixture: fixture checkout dengan invoice yang sudah dibayar Budi, jadi Budi bersaldo
// Rp15.000 dan TokoKopi Rp10.000.
type refundFixture struct {
	checkoutFixture
	refunds *postgres.RefundRepository
}

func newRefundFixture(t *testing.T) refundFixture {
	t.Helper()
	f := refundFixture{checkoutFixture: newCheckoutFixture(t)}
	f.refunds = postgres.NewRefundRepository(f.pool)
	f.pay(t, f.budi.UserID)
	return f
}

// request adalah refund invoice fixture oleh TokoKopi tanpa alasan, dengan reference baru.
func (f refundFixture) request() domain.RefundRequest {
	return domain.RefundRequest{PaymentRequestID: f.invoice.ID, MerchantID: f.merchantID, ReferenceID: uuid.New()}
}

// refund menjalankan req dan mewajibkan refund yang berhasil, untuk menyiapkan keadaan test.
func (f refundFixture) refund(t *testing.T, req domain.RefundRequest) {
	t.Helper()
	got, err := f.refunds.RefundPayment(t.Context(), req)
	if err != nil || got.Status != domain.RefundSucceeded {
		t.Fatalf("prepare refund = %+v, %v; want succeeded", got, err)
	}
}

// paidInvoice membuat invoice TokoKopi lain yang langsung dibayar Budi.
func (f refundFixture) paidInvoice(t *testing.T) domain.PaymentRequest {
	t.Helper()
	invoice := newInvoice(t, f.repo, f.merchantID, 15*time.Minute)
	req := f.checkoutFixture.request()
	req.PaymentRequestID = invoice.ID
	if _, err := f.repo.Checkout(t.Context(), req); err != nil {
		t.Fatalf("pay another invoice: %v", err)
	}
	return invoice
}

// refundState adalah semua yang boleh diubah refund, dalam teks supaya bisa dibandingkan langsung.
type refundState struct {
	checkoutState
	refundRows string
}

func snapshotRefund(t *testing.T, f refundFixture) refundState {
	t.Helper()
	return refundState{
		checkoutState: snapshotCheckout(t, f.checkoutFixture),
		refundRows:    queryString(t, f.pool, "SELECT count(*)::text FROM refunds"),
	}
}

func assertRowCounts(t *testing.T, pool *pgxpool.Pool, want map[string]int) {
	t.Helper()
	for table, n := range want {
		if got := countRows(t, pool, table); got != n {
			t.Errorf("%s has %d rows, want %d", table, got, n)
		}
	}
}

// assertRefundEvent memastikan refund punya tepat satu event outbox yang cocok dengan statusnya,
// milik merchant-nya, masih pending, ke callback_url invoice, dengan data dari refund itu.
func assertRefundEvent(t *testing.T, pool *pgxpool.Pool, r domain.Refund) {
	t.Helper()
	typ, want, err := webhookevent.Refund(r)
	if err != nil {
		t.Fatalf("build expected payload: %v", err)
	}
	var (
		merchantID     uuid.UUID
		target, status string
		n              int
	)
	// Payload dibandingkan di PostgreSQL (isi JSONB, bukan teks), dan event dicari lewat refund_id
	// supaya event refund lain untuk invoice yang sama tidak ikut terbaca.
	err = pool.QueryRow(t.Context(), `
		SELECT merchant_id, target_url, status, count(*) OVER ()
		FROM webhook_logs
		WHERE payment_request_id = $1 AND event_type = $2 AND payload = $3::jsonb`,
		r.PaymentRequestID, string(typ), want).Scan(&merchantID, &target, &status, &n)
	if err != nil {
		t.Fatalf("read %s event with payload %s: %v", typ, want, err)
	}
	wantTarget := queryString(t, pool, "SELECT callback_url FROM payment_requests WHERE id = $1", r.PaymentRequestID)
	if n != 1 || merchantID != r.MerchantID || target != wantTarget || status != "pending" {
		t.Errorf("%s event = %d row(s), merchant %s, to %s, %s; want 1, %s, to %s, pending",
			typ, n, merchantID, target, status, r.MerchantID, wantTarget)
	}
}
