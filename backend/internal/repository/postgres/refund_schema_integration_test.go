//go:build integration

package postgres_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Aturan tabel refunds diuji lewat SQL langsung, supaya setiap constraint bisa dicoba sebelum
// repository refund ada (T2.11).

// refundRow adalah isi satu baris refunds. reason dan failureCode nil berarti NULL.
type refundRow struct {
	merchantID, invoiceID, referenceID uuid.UUID
	amount, status                     string
	reason, failureCode                *string
}

func TestRefunds_Constraints(t *testing.T) {
	pool := testdb.New(t)
	_, merchantID := ledgerOwners(t, pool)
	unknown := uuid.New()

	// valid adalah refund succeeded yang sah untuk invoice baru (supaya uq_refunds_succeeded tidak
	// ikut menolak); tiap kasus mengubah satu hal darinya.
	valid := func() refundRow {
		return refundRow{
			merchantID: merchantID, invoiceID: createPaymentRequest(t, pool, merchantID), referenceID: uuid.New(),
			amount: "10.00", status: string(domain.RefundSucceeded),
		}
	}
	failed := func(r *refundRow, code domain.RefundFailureCode) {
		r.status, r.failureCode = string(domain.RefundFailed), new(string(code))
	}

	tests := []struct {
		name       string
		edit       func(*refundRow)
		code       string // SQLSTATE; kosong berarti INSERT harus berhasil
		constraint string
	}{
		{name: "succeeded", edit: func(*refundRow) {}},
		// Setiap kode kegagalan di domain harus diterima CHECK kolom failure_code.
		{name: "failed insufficient merchant balance", edit: func(r *refundRow) { failed(r, domain.RefundInsufficientMerchantBalance) }},
		{name: "failed wallet balance limit", edit: func(r *refundRow) { failed(r, domain.RefundWalletBalanceLimit) }},
		{name: "pending", edit: func(r *refundRow) { r.status = "pending" }, code: "23514", constraint: "refunds_status_check"},
		{name: "failed without code", edit: func(r *refundRow) { r.status = string(domain.RefundFailed) }, code: "23514", constraint: "chk_refunds_failure"},
		{name: "succeeded with code", edit: func(r *refundRow) { r.failureCode = new(string(domain.RefundWalletBalanceLimit)) }, code: "23514", constraint: "chk_refunds_failure"},
		{name: "unknown failure code", edit: func(r *refundRow) { failed(r, "merchant_inactive") }, code: "23514", constraint: "refunds_failure_code_check"},
		{name: "zero amount", edit: func(r *refundRow) { r.amount = "0" }, code: "23514", constraint: "refunds_amount_check"},
		{name: "reason at limit", edit: func(r *refundRow) { r.reason = new(strings.Repeat("é", 255)) }},
		{name: "reason over limit", edit: func(r *refundRow) { r.reason = new(strings.Repeat("é", 256)) }, code: "23514", constraint: "refunds_reason_check"},
		{name: "empty reason", edit: func(r *refundRow) { r.reason = new("") }, code: "23514", constraint: "refunds_reason_check"},
		{name: "unknown merchant", edit: func(r *refundRow) { r.merchantID = unknown }, code: "23503", constraint: "refunds_merchant_id_fkey"},
		{name: "unknown invoice", edit: func(r *refundRow) { r.invoiceID = unknown }, code: "23503", constraint: "refunds_payment_request_id_fkey"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := valid()
			tt.edit(&r)
			assertPgError(t, insertRefund(t, pool, r), tt.code, tt.constraint)
		})
	}
}

// Satu invoice punya paling banyak satu refund succeeded, sedangkan refund failed boleh berulang.
// Invoice lain tidak terpengaruh. Satu reference hanya untuk satu refund, termasuk antar-invoice.
func TestRefunds_Uniques(t *testing.T) {
	pool := testdb.New(t)
	_, merchantID := ledgerOwners(t, pool)
	invoiceID := createPaymentRequest(t, pool, merchantID)
	other := createPaymentRequest(t, pool, merchantID)

	refund := func(invoice uuid.UUID, status domain.RefundStatus) refundRow {
		r := refundRow{merchantID: merchantID, invoiceID: invoice, referenceID: uuid.New(), amount: "10.00", status: string(status)}
		if status == domain.RefundFailed {
			r.failureCode = new(string(domain.RefundInsufficientMerchantBalance))
		}
		return r
	}

	assertPgError(t, insertRefund(t, pool, refund(invoiceID, domain.RefundFailed)), "", "")
	assertPgError(t, insertRefund(t, pool, refund(invoiceID, domain.RefundFailed)), "", "")
	assertPgError(t, insertRefund(t, pool, refund(invoiceID, domain.RefundSucceeded)), "", "")
	assertPgError(t, insertRefund(t, pool, refund(invoiceID, domain.RefundSucceeded)), "23505", "uq_refunds_succeeded")
	assertPgError(t, insertRefund(t, pool, refund(other, domain.RefundSucceeded)), "", "")

	reused := refund(invoiceID, domain.RefundFailed)
	assertPgError(t, insertRefund(t, pool, reused), "", "")
	reused.invoiceID = other
	assertPgError(t, insertRefund(t, pool, reused), "23505", "refunds_reference_id_key")
}

// insertRefund menulis satu baris refunds; id dan created_at dari default.
func insertRefund(t *testing.T, pool *pgxpool.Pool, r refundRow) error {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO refunds (payment_request_id, merchant_id, amount, status, reason, failure_code, reference_id)
		VALUES ($1, $2, $3::numeric, $4, $5, $6, $7)`,
		r.invoiceID, r.merchantID, r.amount, r.status, r.reason, r.failureCode, r.referenceID)
	return err
}
