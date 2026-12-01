//go:build integration

package postgres_test

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhookevent"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCheckout(t *testing.T) {
	f := newCheckoutFixture(t)
	walletBefore := queryTime(t, f.pool, "SELECT updated_at FROM wallets WHERE id = $1", f.budi.ID)
	merchantBefore := queryTime(t, f.pool, "SELECT updated_at FROM merchants WHERE id = $1", f.merchantID)
	req := f.request()

	got, err := f.repo.Checkout(t.Context(), req)
	if err != nil {
		t.Fatalf("Checkout: %v", err)
	}

	paid := got.Invoice
	if paid.ID != f.invoice.ID || paid.Status != domain.PaymentRequestPaid || !paid.PaidBy(f.budi.UserID) || paid.PaidAt == nil {
		t.Fatalf("invoice = %+v, want %s paid by %s", paid, f.invoice.ID, f.budi.UserID)
	}
	assertUTC(t, *paid.PaidAt, paid.ExpiresAt, paid.CreatedAt, paid.UpdatedAt)
	if got.ReferenceID != req.ReferenceID || got.WalletID != f.budi.ID || got.BalanceAfter != 1_500_000 {
		t.Errorf("checkout = reference %s, wallet %s, balance after %d; want %s, %s, 1500000",
			got.ReferenceID, got.WalletID, got.BalanceAfter, req.ReferenceID, f.budi.ID)
	}

	// Saldo pindah dari Budi ke TokoKopi, dua baris ledger satu reference, keduanya terkait invoice.
	assertBalance(t, f.pool, f.budi.ID, "15000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "10000.00")
	assertInvoiceLedger(t, f.pool, req.ReferenceID, []invoiceLedgerRow{
		{owner: f.merchantID, typ: "payment_in", amount: "10000.00", balanceAfter: "10000.00", invoiceID: f.invoice.ID},
		{owner: f.budi.ID, typ: "payment_out", amount: "10000.00", balanceAfter: "15000.00", invoiceID: f.invoice.ID},
	})
	if status, _ := invoiceState(t, f.pool, f.invoice.ID); status != domain.PaymentRequestPaid {
		t.Errorf("stored status = %s, want paid", status)
	}
	assertPaymentSucceededEvent(t, f.pool, paid)
	// Tidak ada trigger updated_at, jadi kedua UPDATE saldo wajib mengisinya sendiri.
	if !queryTime(t, f.pool, "SELECT updated_at FROM wallets WHERE id = $1", f.budi.ID).After(walletBefore) {
		t.Error("wallets.updated_at did not move forward")
	}
	if !queryTime(t, f.pool, "SELECT updated_at FROM merchants WHERE id = $1", f.merchantID).After(merchantBefore) {
		t.Error("merchants.updated_at did not move forward")
	}

	// Budi membayar lagi: dengan reference baru (tab lain, Idempotency-Key baru) dan dengan
	// reference yang sama (catatan Redis hilang). Keduanya mendapat pembayaran yang sama, tanpa
	// uang berpindah lagi.
	for name, ref := range map[string]uuid.UUID{"new reference": uuid.New(), "same reference": req.ReferenceID} {
		retry := req
		retry.ReferenceID = ref
		again, err := f.repo.Checkout(t.Context(), retry)
		if err != nil {
			t.Fatalf("retry with %s: %v", name, err)
		}
		if !reflect.DeepEqual(again, got) {
			t.Errorf("retry with %s = %+v\nwant the first checkout %+v", name, again, got)
		}
	}
	assertBalance(t, f.pool, f.budi.ID, "15000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "10000.00")
	if n := countRows(t, f.pool, "transactions"); n != 2 {
		t.Errorf("transactions has %d rows after retries, want 2", n)
	}
	// Retry tidak menulis event kedua: merchant hanya diberi tahu sekali.
	if n := countRows(t, f.pool, "webhook_logs"); n != 1 {
		t.Errorf("webhook_logs has %d rows after retries, want 1", n)
	}
}

// Setiap penolakan membiarkan saldo kedua pihak, ledger, dan status invoice persis seperti sebelumnya.
func TestCheckout_Rejected(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, f checkoutFixture, req *domain.CheckoutRequest)
		wantErr error
	}{
		{"unknown invoice", func(_ *testing.T, _ checkoutFixture, req *domain.CheckoutRequest) {
			req.PaymentRequestID = uuid.New()
		}, domain.ErrPaymentRequestNotFound},
		{"paid by another user", func(t *testing.T, f checkoutFixture, _ *domain.CheckoutRequest) {
			sari := walletWithBalance(t, f.pool, "sari@example.com", 5_000_000)
			f.pay(t, sari.UserID)
		}, domain.ErrPaymentRequestAlreadyPaid},
		{"refunded, even for its payer", func(t *testing.T, f checkoutFixture, _ *domain.CheckoutRequest) {
			f.pay(t, f.budi.UserID)
			exec(t, f.pool, "UPDATE payment_requests SET status = 'refunded' WHERE id = $1", f.invoice.ID)
		}, domain.ErrPaymentRequestAlreadyPaid},
		{"marked expired by the scanner", func(t *testing.T, f checkoutFixture, _ *domain.CheckoutRequest) {
			exec(t, f.pool, "UPDATE payment_requests SET status = 'expired' WHERE id = $1", f.invoice.ID)
		}, domain.ErrPaymentRequestExpired},
		// Scanner belum berjalan: status masih pending, tetapi batas bayar sudah tercapai.
		{"pending at its expiry instant", func(_ *testing.T, f checkoutFixture, req *domain.CheckoutRequest) {
			req.Now = f.invoice.ExpiresAt
		}, domain.ErrPaymentRequestExpired},
		{"insufficient balance", func(t *testing.T, f checkoutFixture, _ *domain.CheckoutRequest) {
			exec(t, f.pool, "UPDATE wallets SET balance = 9999.99 WHERE id = $1", f.budi.ID)
		}, domain.ErrInsufficientBalance},
		{"payer disabled", func(t *testing.T, f checkoutFixture, _ *domain.CheckoutRequest) {
			exec(t, f.pool, "UPDATE users SET is_active = false WHERE id = $1", f.budi.UserID)
		}, domain.ErrUserInactive},
		{"merchant disabled", func(t *testing.T, f checkoutFixture, _ *domain.CheckoutRequest) {
			exec(t, f.pool, "UPDATE users SET is_active = false WHERE id = $1", f.merchantUserID)
		}, domain.ErrMerchantInactive},
		{"merchant balance at the limit", func(t *testing.T, f checkoutFixture, _ *domain.CheckoutRequest) {
			exec(t, f.pool, "UPDATE merchants SET balance = $2::numeric * 0.01 WHERE id = $1", f.merchantID, int64(domain.MaxMoney))
		}, domain.ErrBalanceLimitExceeded},
		{"payer without a wallet (merchant account)", func(_ *testing.T, f checkoutFixture, req *domain.CheckoutRequest) {
			req.UserID = f.merchantUserID
		}, domain.ErrWalletNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			req := f.request()
			tt.prepare(t, f, &req)
			before := snapshotCheckout(t, f)

			_, err := f.repo.Checkout(t.Context(), req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Checkout err = %v, want %v", err, tt.wantErr)
			}
			if after := snapshotCheckout(t, f); after != before {
				t.Errorf("state changed:\nbefore %+v\nafter  %+v", before, after)
			}
		})
	}
}

// Idempotency-Key yang sama dipakai untuk invoice lain setelah catatan Redis hilang: UNIQUE
// (reference_id, type) menolaknya, dan invoice kedua tetap pending tanpa saldo berubah.
func TestCheckout_ReferenceReusedForAnotherInvoice(t *testing.T) {
	f := newCheckoutFixture(t)
	req := f.request()
	if _, err := f.repo.Checkout(t.Context(), req); err != nil {
		t.Fatalf("first checkout: %v", err)
	}
	second := newInvoice(t, f.repo, f.merchantID, 15*time.Minute)

	req.PaymentRequestID = second.ID
	_, err := f.repo.Checkout(t.Context(), req)
	if !errors.Is(err, domain.ErrReferenceReused) {
		t.Fatalf("Checkout err = %v, want ErrReferenceReused", err)
	}
	if status, _ := invoiceState(t, f.pool, second.ID); status != domain.PaymentRequestPending {
		t.Errorf("second invoice status = %s, want pending", status)
	}
	assertBalance(t, f.pool, f.budi.ID, "15000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "10000.00")
	if n := countRows(t, f.pool, "transactions"); n != 2 {
		t.Errorf("transactions has %d rows, want 2", n)
	}
}

// INSERT ledger terakhir (payment_in) gagal setelah kedua saldo diubah dan payment_out ditulis:
// semuanya ikut batal karena satu transaction.
func TestCheckout_RollbackWhenLastLedgerInsertFails(t *testing.T) {
	f := newCheckoutFixture(t)
	failLedgerInserts(t, f.pool, "payment_in")
	before := snapshotCheckout(t, f)

	if _, err := f.repo.Checkout(t.Context(), f.request()); err == nil {
		t.Fatal("Checkout err = nil, want the forced ledger failure")
	}
	if after := snapshotCheckout(t, f); after != before {
		t.Errorf("state changed:\nbefore %+v\nafter  %+v", before, after)
	}
}

// Pembayaran dan event outbox ada di satu transaction: tidak ada pembayaran tanpa event, dan tidak
// ada event untuk pembayaran yang batal.
func TestCheckout_PaymentAndEventCommitTogether(t *testing.T) {
	tests := map[string]string{
		// INSERT outbox gagal: saldo, ledger, dan invoice yang sudah ditulis ikut batal.
		"event insert fails": `
			CREATE TRIGGER fail_checkout BEFORE INSERT ON webhook_logs
			FOR EACH ROW EXECUTE FUNCTION fail_checkout()`,
		// COMMIT gagal setelah event ditulis (trigger DEFERRED baru jalan saat COMMIT): event ikut
		// batal, jadi worker tidak memberi tahu merchant tentang pembayaran yang tidak terjadi.
		"commit fails": `
			CREATE CONSTRAINT TRIGGER fail_checkout AFTER UPDATE ON payment_requests
			DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW EXECUTE FUNCTION fail_checkout()`,
	}
	for name, trigger := range tests {
		t.Run(name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			exec(t, f.pool, `
				CREATE FUNCTION fail_checkout() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION 'forced checkout failure'; END $$`)
			exec(t, f.pool, trigger)
			before := snapshotCheckout(t, f)

			if _, err := f.repo.Checkout(t.Context(), f.request()); err == nil {
				t.Fatal("Checkout err = nil, want the forced failure")
			}
			if after := snapshotCheckout(t, f); after != before {
				t.Errorf("state changed:\nbefore %+v\nafter  %+v", before, after)
			}
		})
	}
}

// Sepuluh user membayar invoice yang sama bersamaan: lock invoice membuat mereka antre, tepat satu
// yang membayar, sisanya melihat invoice sudah paid. Saldo merchant bertambah sekali.
func TestCheckout_ConcurrentPayers(t *testing.T) {
	f := newCheckoutFixture(t)
	const n = 10
	payers := make([]domain.Wallet, n)
	for i := range payers {
		payers[i] = walletWithBalance(t, f.pool, fmt.Sprintf("payer%d@example.com", i), 2_500_000)
	}

	errs := concurrently(t, f.pool, n, func(i int) error {
		req := f.request()
		req.UserID = payers[i].UserID
		_, err := f.repo.Checkout(t.Context(), req)
		return err
	})

	winner := -1
	for i, err := range errs {
		switch {
		case err == nil && winner == -1:
			winner = i
		case err == nil:
			t.Errorf("payers %d and %d both paid", winner, i)
		case !errors.Is(err, domain.ErrPaymentRequestAlreadyPaid):
			t.Errorf("payer %d: err = %v, want ErrPaymentRequestAlreadyPaid", i, err)
		}
	}
	if winner == -1 {
		t.Fatal("no payer succeeded")
	}
	for i, p := range payers {
		want := "25000.00"
		if i == winner {
			want = "15000.00"
		}
		assertBalance(t, f.pool, p.ID, want)
	}
	assertMerchantBalance(t, f.pool, f.merchantID, "10000.00")
	if got := queryString(t, f.pool, "SELECT count(*)::text FROM transactions WHERE payment_request_id = $1", f.invoice.ID); got != "2" {
		t.Errorf("ledger rows for the invoice = %s, want 2", got)
	}
}

// Budi menekan bayar dari sepuluh tab bersamaan, masing-masing dengan Idempotency-Key sendiri:
// satu membayar, sembilan lainnya mendapat pembayaran yang sama tanpa uang berpindah lagi.
func TestCheckout_ConcurrentRetriesBySamePayer(t *testing.T) {
	f := newCheckoutFixture(t)
	const n = 10
	results := make([]domain.Checkout, n)

	errs := concurrently(t, f.pool, n, func(i int) error {
		var err error
		results[i], err = f.repo.Checkout(t.Context(), f.request())
		return err
	})

	for i, err := range errs {
		if err != nil {
			t.Fatalf("tab %d: %v", i, err)
		}
		if !reflect.DeepEqual(results[i], results[0]) {
			t.Errorf("tab %d = %+v\nwant the same checkout as tab 0 %+v", i, results[i], results[0])
		}
	}
	assertBalance(t, f.pool, f.budi.ID, "15000.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "10000.00")
	if n := countRows(t, f.pool, "transactions"); n != 2 {
		t.Errorf("transactions has %d rows, want 2", n)
	}
}

// Budi (saldo Rp70.000) membayar sepuluh invoice berbeda @Rp10.000 bersamaan. Lock invoice tidak
// mengantrekan mereka (invoicenya beda), jadi lock wallet yang menjaga saldo: tepat 7 berhasil.
func TestCheckout_ConcurrentInvoicesFromOneWallet(t *testing.T) {
	f := newCheckoutFixture(t)
	exec(t, f.pool, "UPDATE wallets SET balance = 70000 WHERE id = $1", f.budi.ID)
	const n = 10
	invoices := make([]domain.PaymentRequest, n)
	for i := range invoices {
		invoices[i] = newInvoice(t, f.repo, f.merchantID, 15*time.Minute)
	}

	errs := concurrently(t, f.pool, n, func(i int) error {
		req := f.request()
		req.PaymentRequestID = invoices[i].ID
		_, err := f.repo.Checkout(t.Context(), req)
		return err
	})

	paid := 0
	for i, err := range errs {
		switch {
		case err == nil:
			paid++
		case !errors.Is(err, domain.ErrInsufficientBalance):
			t.Errorf("invoice %d: err = %v, want nil or ErrInsufficientBalance", i, err)
		}
	}
	if paid != 7 {
		t.Errorf("%d invoices paid, want 7", paid)
	}
	assertBalance(t, f.pool, f.budi.ID, "0.00")
	assertMerchantBalance(t, f.pool, f.merchantID, "70000.00")
	assertBalancesAfter(t, f.pool, f.budi.ID, "payment_out",
		"0.00", "10000.00", "20000.00", "30000.00", "40000.00", "50000.00", "60000.00")
}

// Sepuluh user membayar sepuluh invoice TokoKopi bersamaan: lock merchant yang menjaga saldo
// merchant, jadi semua pembayaran ikut terhitung.
func TestCheckout_ConcurrentPaymentsToOneMerchant(t *testing.T) {
	f := newCheckoutFixture(t)
	const n = 10
	payers := make([]domain.Wallet, n)
	invoices := make([]domain.PaymentRequest, n)
	for i := range n {
		payers[i] = walletWithBalance(t, f.pool, fmt.Sprintf("payer%d@example.com", i), 2_500_000)
		invoices[i] = newInvoice(t, f.repo, f.merchantID, 15*time.Minute)
	}

	errs := concurrently(t, f.pool, n, func(i int) error {
		req := f.request()
		req.UserID, req.PaymentRequestID = payers[i].UserID, invoices[i].ID
		_, err := f.repo.Checkout(t.Context(), req)
		return err
	})

	for i, err := range errs {
		if err != nil {
			t.Errorf("payer %d: %v", i, err)
		}
	}
	assertMerchantBalance(t, f.pool, f.merchantID, "100000.00")
	got := queryString(t, f.pool, `
		SELECT string_agg(balance_after::text, ' ' ORDER BY balance_after)
		FROM transactions WHERE merchant_id = $1 AND type = 'payment_in'`, f.merchantID)
	if want := "10000.00 20000.00 30000.00 40000.00 50000.00 60000.00 70000.00 80000.00 90000.00 100000.00"; got != want {
		t.Errorf("payment_in balance_after = %s, want %s", got, want)
	}
}

func TestCheckout_DatabaseDown(t *testing.T) {
	f := newCheckoutFixture(t)
	f.pool.Close()

	_, err := f.repo.Checkout(t.Context(), f.request())
	if err == nil || errors.Is(err, domain.ErrPaymentRequestNotFound) {
		t.Errorf("Checkout err = %v, want a database error", err)
	}
}

// checkoutFixture: Budi (saldo Rp25.000) dan TokoKopi (saldo 0) dengan satu invoice pending
// Rp10.000 yang berlaku 15 menit.
type checkoutFixture struct {
	pool           *pgxpool.Pool
	repo           *postgres.PaymentRequestRepository
	budi           domain.Wallet
	merchantID     uuid.UUID
	merchantUserID uuid.UUID
	invoice        domain.PaymentRequest
}

func newCheckoutFixture(t *testing.T) checkoutFixture {
	t.Helper()
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 2_500_000)
	owner, merchant, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(t.Context(), "toko@example.com", "hash", newMerchant("a"))
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	return checkoutFixture{
		pool:           pool,
		repo:           repo,
		budi:           budi,
		merchantID:     merchant.ID,
		merchantUserID: owner.ID,
		invoice:        newInvoice(t, repo, merchant.ID, 15*time.Minute),
	}
}

// request adalah checkout invoice fixture oleh Budi, dengan reference baru.
func (f checkoutFixture) request() domain.CheckoutRequest {
	return domain.CheckoutRequest{
		PaymentRequestID: f.invoice.ID,
		UserID:           f.budi.UserID,
		ReferenceID:      uuid.New(),
		Now:              time.Now(),
	}
}

// pay membayar invoice fixture oleh userID lewat repository, untuk menyiapkan keadaan test.
func (f checkoutFixture) pay(t *testing.T, userID uuid.UUID) {
	t.Helper()
	req := f.request()
	req.UserID = userID
	if _, err := f.repo.Checkout(t.Context(), req); err != nil {
		t.Fatalf("pay invoice: %v", err)
	}
}

// checkoutState adalah semua yang boleh diubah checkout, dalam teks supaya bisa dibandingkan langsung.
type checkoutState struct {
	budiBalance, merchantBalance, invoiceStatus, ledgerRows, webhookRows string
}

func snapshotCheckout(t *testing.T, f checkoutFixture) checkoutState {
	t.Helper()
	return checkoutState{
		budiBalance:     queryString(t, f.pool, "SELECT balance::text FROM wallets WHERE id = $1", f.budi.ID),
		merchantBalance: queryString(t, f.pool, "SELECT balance::text FROM merchants WHERE id = $1", f.merchantID),
		invoiceStatus:   queryString(t, f.pool, "SELECT status FROM payment_requests WHERE id = $1", f.invoice.ID),
		ledgerRows:      queryString(t, f.pool, "SELECT count(*)::text FROM transactions"),
		webhookRows:     queryString(t, f.pool, "SELECT count(*)::text FROM webhook_logs"),
	}
}

func assertMerchantBalance(t *testing.T, pool *pgxpool.Pool, merchantID uuid.UUID, want string) {
	t.Helper()
	if got := queryString(t, pool, "SELECT balance::text FROM merchants WHERE id = $1", merchantID); got != want {
		t.Errorf("merchant %s balance = %s, want %s", merchantID, got, want)
	}
}

// invoiceLedgerRow adalah satu baris ledger invoice; owner = wallet_id atau merchant_id.
type invoiceLedgerRow struct {
	owner        uuid.UUID
	typ          string
	amount       string
	balanceAfter string
	invoiceID    uuid.UUID
}

func assertInvoiceLedger(t *testing.T, pool *pgxpool.Pool, referenceID uuid.UUID, want []invoiceLedgerRow) {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		SELECT coalesce(wallet_id, merchant_id), type, amount::text, balance_after::text, payment_request_id
		FROM transactions WHERE reference_id = $1 ORDER BY type`, referenceID)
	if err != nil {
		t.Fatalf("query ledger: %v", err)
	}
	defer rows.Close()

	var got []invoiceLedgerRow
	for rows.Next() {
		var r invoiceLedgerRow
		if err := rows.Scan(&r.owner, &r.typ, &r.amount, &r.balanceAfter, &r.invoiceID); err != nil {
			t.Fatalf("scan ledger: %v", err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ledger = %+v\nwant %+v", got, want)
	}
}

// assertPaymentSucceededEvent memastikan event outbox invoice paid: payment.succeeded milik
// merchant-nya, masih pending, ke callback_url invoice, dengan data dari invoice itu.
func assertPaymentSucceededEvent(t *testing.T, pool *pgxpool.Pool, paid domain.PaymentRequest) {
	t.Helper()
	want, err := webhookevent.PaymentSucceeded(paid)
	if err != nil {
		t.Fatalf("build expected payload: %v", err)
	}
	var (
		merchantID                   uuid.UUID
		typ, target, status, payload string
		samePayload                  bool
	)
	// JSONB menyimpan isi, bukan teks aslinya (urutan field bisa berubah), jadi isinya dibandingkan
	// di PostgreSQL.
	err = pool.QueryRow(t.Context(), `
		SELECT merchant_id, event_type, target_url, status, payload::text, payload = $2::jsonb
		FROM webhook_logs WHERE payment_request_id = $1`, paid.ID, want).
		Scan(&merchantID, &typ, &target, &status, &payload, &samePayload)
	if err != nil {
		t.Fatalf("read webhook event: %v", err)
	}
	if merchantID != paid.MerchantID || typ != "payment.succeeded" || target != paid.CallbackURL || status != "pending" {
		t.Errorf("event = merchant %s, %s to %s, %s; want %s, payment.succeeded to %s, pending",
			merchantID, typ, target, status, paid.MerchantID, paid.CallbackURL)
	}
	if !samePayload {
		t.Errorf("payload = %s\nwant %s", payload, want)
	}
}

func queryTime(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) time.Time {
	t.Helper()
	var tm time.Time
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&tm); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return tm
}
