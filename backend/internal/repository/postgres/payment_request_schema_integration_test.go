//go:build integration

package postgres_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Aturan tabel payment_requests diuji lewat SQL langsung, seperti tabel transactions, supaya setiap
// constraint bisa dicoba dengan nilai yang tidak pernah dikirim repository (mis. status paid).

func TestPaymentRequests_Constraints(t *testing.T) {
	pool := testdb.New(t)
	_, merchantID := ledgerOwners(t, pool)
	payerID := createUser(t, pool, "sari@example.com").ID

	// valid adalah baris sah; tiap kasus mengubah satu hal darinya. paidAt true mengisi paid_at.
	type row struct {
		amount, status, callbackURL string
		description                 *string
		paidBy                      *uuid.UUID
		paidAt                      bool
		ttl                         time.Duration
	}
	valid := func() row {
		return row{amount: "25000.50", status: string(domain.PaymentRequestPending), callbackURL: "https://toko.example/webhook", ttl: 24 * time.Hour}
	}
	paid := func(r *row, status domain.PaymentRequestStatus) {
		r.status, r.paidBy, r.paidAt = string(status), &payerID, true
	}
	unknownUser := uuid.New()

	tests := []struct {
		name       string
		edit       func(*row)
		code       string // SQLSTATE; kosong berarti INSERT harus berhasil
		constraint string
	}{
		{name: "pending", edit: func(*row) {}},
		{name: "paid", edit: func(r *row) { paid(r, domain.PaymentRequestPaid) }},
		{name: "expired", edit: func(r *row) { r.status = string(domain.PaymentRequestExpired) }},
		{name: "refunded keeps payer", edit: func(r *row) { paid(r, domain.PaymentRequestRefunded) }},
		{name: "unknown status", edit: func(r *row) { r.status = "cancelled" }, code: "23514", constraint: "payment_requests_status_check"},
		{name: "paid without payer", edit: func(r *row) { paid(r, domain.PaymentRequestPaid); r.paidBy = nil }, code: "23514", constraint: "chk_payment_requests_paid"},
		{name: "paid without paid_at", edit: func(r *row) { paid(r, domain.PaymentRequestPaid); r.paidAt = false }, code: "23514", constraint: "chk_payment_requests_paid"},
		{name: "pending with payer", edit: func(r *row) { r.paidBy = &payerID }, code: "23514", constraint: "chk_payment_requests_paid"},
		{name: "pending with paid_at", edit: func(r *row) { r.paidAt = true }, code: "23514", constraint: "chk_payment_requests_paid"},
		{name: "expired with payer", edit: func(r *row) { paid(r, domain.PaymentRequestExpired) }, code: "23514", constraint: "chk_payment_requests_paid"},
		{name: "unknown payer", edit: func(r *row) { paid(r, domain.PaymentRequestPaid); r.paidBy = &unknownUser }, code: "23503", constraint: "payment_requests_paid_by_user_id_fkey"},
		{name: "zero amount", edit: func(r *row) { r.amount = "0" }, code: "23514", constraint: "payment_requests_amount_check"},
		{name: "description at limit", edit: func(r *row) { r.description = new(strings.Repeat("é", 255)) }},
		{name: "description over limit", edit: func(r *row) { r.description = new(strings.Repeat("é", 256)) }, code: "23514", constraint: "payment_requests_description_check"},
		{name: "empty description", edit: func(r *row) { r.description = new("") }, code: "23514", constraint: "payment_requests_description_check"},
		{name: "empty callback url", edit: func(r *row) { r.callbackURL = "" }, code: "23514", constraint: "payment_requests_callback_url_check"},
		{name: "expires at creation", edit: func(r *row) { r.ttl = 0 }, code: "23514", constraint: "chk_payment_requests_expiry"},
		{name: "expires before creation", edit: func(r *row) { r.ttl = -time.Minute }, code: "23514", constraint: "chk_payment_requests_expiry"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := valid()
			tt.edit(&r)
			// paid_at dan expires_at dihitung dari now() yang sama dengan created_at.
			_, err := pool.Exec(t.Context(), `
				INSERT INTO payment_requests (merchant_id, amount, description, callback_url, status, paid_by_user_id, expires_at, paid_at)
				VALUES ($1, $2::numeric, $3, $4, $5, $6, now() + $7::interval, CASE WHEN $8::bool THEN now() END)`,
				merchantID, r.amount, r.description, r.callbackURL, r.status, r.paidBy, r.ttl, r.paidAt)
			assertPgError(t, err, tt.code, tt.constraint)
		})
	}

	t.Run("unknown merchant", func(t *testing.T) {
		_, err := pool.Exec(t.Context(), `
			INSERT INTO payment_requests (merchant_id, amount, callback_url, expires_at)
			VALUES ($1, 10.00, 'https://toko.example/webhook', now() + interval '1 hour')`, uuid.New())
		assertPgError(t, err, "23503", "payment_requests_merchant_id_fkey")
	})
}

// Baris pembayaran dan refund wajib menunjuk invoice yang ada; jenis lain tidak boleh.
func TestTransactions_PaymentRequestLink(t *testing.T) {
	pool := testdb.New(t)
	walletID, merchantID := ledgerOwners(t, pool)
	invoice := createPaymentRequest(t, pool, merchantID)
	missing := uuid.New()

	tests := []struct {
		name       string
		edit       func(*entry)
		code       string
		constraint string
	}{
		{name: "payment_out with invoice", edit: func(e *entry) { e.typ, e.paymentRequestID = "payment_out", &invoice }},
		{name: "refund_in with invoice", edit: func(e *entry) { e.typ, e.paymentRequestID = "refund_in", &invoice }},
		{name: "payment_out without invoice", edit: func(e *entry) { e.typ = "payment_out" }, code: "23514", constraint: "chk_transactions_payment_request"},
		{name: "refund_in without invoice", edit: func(e *entry) { e.typ = "refund_in" }, code: "23514", constraint: "chk_transactions_payment_request"},
		{name: "transfer with invoice", edit: func(e *entry) { e.typ, e.paymentRequestID = "transfer_in", &invoice }, code: "23514", constraint: "chk_transactions_payment_request"},
		{name: "topup with invoice", edit: func(e *entry) { e.paymentRequestID = &invoice }, code: "23514", constraint: "chk_transactions_payment_request"},
		{name: "unknown invoice", edit: func(e *entry) { e.typ, e.paymentRequestID = "payment_out", &missing }, code: "23503", constraint: "transactions_payment_request_id_fkey"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := entry{walletID: &walletID, typ: "topup_simulated", amount: "10.00", balanceAfter: "10.00", referenceID: uuid.New()}
			tt.edit(&e)
			assertPgError(t, insertEntry(t, pool, e), tt.code, tt.constraint)
		})
	}
}

// Satu invoice punya paling banyak satu baris per jenis, walaupun reference_id-nya berbeda: invoice
// tidak bisa dibayar atau di-refund dua kali. Invoice lain tidak terpengaruh.
func TestTransactions_UniquePaymentRequestPerType(t *testing.T) {
	pool := testdb.New(t)
	walletID, merchantID := ledgerOwners(t, pool)
	invoice := createPaymentRequest(t, pool, merchantID)
	other := createPaymentRequest(t, pool, merchantID)

	out := func(pr uuid.UUID) entry {
		return entry{walletID: &walletID, typ: "payment_out", amount: "10.00", balanceAfter: "0.00", referenceID: uuid.New(), paymentRequestID: &pr}
	}
	in := entry{merchantID: &merchantID, typ: "payment_in", amount: "10.00", balanceAfter: "10.00", referenceID: uuid.New(), paymentRequestID: &invoice}

	assertPgError(t, insertEntry(t, pool, out(invoice)), "", "")
	assertPgError(t, insertEntry(t, pool, in), "", "")
	assertPgError(t, insertEntry(t, pool, out(invoice)), "23505", "uq_transactions_payment_request_type")
	assertPgError(t, insertEntry(t, pool, out(other)), "", "")
}

// createPaymentRequest membuat invoice pending milik merchantID yang berlaku satu jam.
func createPaymentRequest(t *testing.T, pool *pgxpool.Pool, merchantID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO payment_requests (merchant_id, amount, callback_url, expires_at)
		VALUES ($1, 10.00, 'https://toko.example/webhook', now() + interval '1 hour')
		RETURNING id`, merchantID).Scan(&id)
	if err != nil {
		t.Fatalf("create payment request: %v", err)
	}
	return id
}
