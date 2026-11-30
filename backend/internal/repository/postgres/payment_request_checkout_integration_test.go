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
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
)

func TestGetPaymentRequestForCheckout(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	walletID, merchantID := ledgerOwners(t, pool)

	created, err := repo.CreatePaymentRequest(t.Context(), domain.PaymentRequestDraft{
		MerchantID:  merchantID,
		Amount:      2_500_050,
		Description: new("Kopi susu 2 gelas"),
		CallbackURL: "https://toko.example/webhook",
		TTL:         15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("create payment request: %v", err)
	}

	found, err := repo.GetPaymentRequestForCheckout(t.Context(), created.ID)
	if err != nil {
		t.Fatalf("GetPaymentRequestForCheckout: %v", err)
	}
	if found.MerchantName != "TokoKopi" {
		t.Errorf("merchant name = %q, want TokoKopi", found.MerchantName)
	}
	// DeepEqual: Description pointer, jadi yang dibandingkan isinya, bukan alamatnya.
	if !reflect.DeepEqual(found.Invoice, created) {
		t.Errorf("invoice = %+v\nwant the created invoice %+v", found.Invoice, created)
	}

	// Setelah dibayar: pembayar dan waktu bayar ikut terbaca, dalam UTC.
	markPaid(t, pool, created.ID, walletID)
	found, err = repo.GetPaymentRequestForCheckout(t.Context(), created.ID)
	if err != nil {
		t.Fatalf("GetPaymentRequestForCheckout after paid: %v", err)
	}
	var budi uuid.UUID
	if err := pool.QueryRow(t.Context(), "SELECT user_id FROM wallets WHERE id = $1", walletID).Scan(&budi); err != nil {
		t.Fatalf("wallet owner: %v", err)
	}
	invoice := found.Invoice
	if invoice.Status != domain.PaymentRequestPaid || !invoice.PaidBy(budi) || invoice.PaidAt == nil {
		t.Fatalf("status, paid by, paid at = %s, %v, %v, want paid by %s", invoice.Status, invoice.PaidByUserID, invoice.PaidAt, budi)
	}
	assertUTC(t, *invoice.PaidAt, invoice.ExpiresAt, invoice.CreatedAt, invoice.UpdatedAt)
}

// Status dibaca apa adanya: pending yang sudah lewat batas tetap pending di repository, usecase
// yang menampilkannya expired.
func TestGetPaymentRequestForCheckout_PastExpiryStaysPending(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	_, merchantID := ledgerOwners(t, pool)
	invoice := newInvoice(t, repo, merchantID, 5*time.Minute)
	_, err := pool.Exec(t.Context(), `
		UPDATE payment_requests
		SET created_at = now() - interval '1 hour', expires_at = now() - interval '1 minute'
		WHERE id = $1`, invoice.ID)
	if err != nil {
		t.Fatalf("move invoice into the past: %v", err)
	}

	found, err := repo.GetPaymentRequestForCheckout(t.Context(), invoice.ID)
	if err != nil {
		t.Fatalf("GetPaymentRequestForCheckout: %v", err)
	}
	if found.Invoice.Status != domain.PaymentRequestPending {
		t.Errorf("status = %s, want pending", found.Invoice.Status)
	}
}

func TestGetPaymentRequestForCheckout_NotFound(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)

	_, err := repo.GetPaymentRequestForCheckout(t.Context(), uuid.New())
	if !errors.Is(err, domain.ErrPaymentRequestNotFound) {
		t.Errorf("err = %v, want ErrPaymentRequestNotFound", err)
	}
}

// Database mati bukan "invoice tidak ada": handler harus menjawab 500, bukan 404.
func TestGetPaymentRequestForCheckout_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	pool.Close()

	_, err := repo.GetPaymentRequestForCheckout(t.Context(), uuid.New())
	if err == nil || errors.Is(err, domain.ErrPaymentRequestNotFound) {
		t.Errorf("err = %v, want a database error other than ErrPaymentRequestNotFound", err)
	}
}
