//go:build integration

package postgres_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
)

func TestCreatePaymentRequest(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	_, merchantID := ledgerOwners(t, pool)

	draft := domain.PaymentRequestDraft{
		MerchantID:  merchantID,
		Amount:      2_500_050,
		Description: new("Kopi susu 2 gelas"),
		CallbackURL: "https://toko.example/webhook",
		TTL:         15 * time.Minute,
	}
	invoice, err := repo.CreatePaymentRequest(t.Context(), draft)
	if err != nil {
		t.Fatalf("CreatePaymentRequest: %v", err)
	}

	if invoice.ID == uuid.Nil || invoice.ID.Version() != 7 {
		t.Errorf("id = %s, want a UUIDv7", invoice.ID)
	}
	if invoice.MerchantID != merchantID || invoice.Amount != 2_500_050 || invoice.CallbackURL != draft.CallbackURL {
		t.Errorf("invoice = %+v, want the draft values", invoice)
	}
	if invoice.Description == nil || *invoice.Description != "Kopi susu 2 gelas" {
		t.Errorf("description = %v, want Kopi susu 2 gelas", invoice.Description)
	}
	if invoice.Status != domain.PaymentRequestPending || invoice.PaidByUserID != nil || invoice.PaidAt != nil {
		t.Errorf("status, paid by, paid at = %s, %v, %v, want pending without payer", invoice.Status, invoice.PaidByUserID, invoice.PaidAt)
	}
	// Masa berlaku dihitung dari created_at di database, jadi selisihnya tepat TTL.
	if got := invoice.ExpiresAt.Sub(invoice.CreatedAt); got != draft.TTL {
		t.Errorf("expires_at - created_at = %v, want %v", got, draft.TTL)
	}
	assertUTC(t, invoice.ExpiresAt, invoice.CreatedAt, invoice.UpdatedAt)

	// Nilai yang tersimpan sama dengan yang dikembalikan (bukan hanya disalin dari draft).
	var amount, description string
	err = pool.QueryRow(t.Context(),
		"SELECT amount::text, description FROM payment_requests WHERE id = $1", invoice.ID).Scan(&amount, &description)
	if err != nil {
		t.Fatalf("read payment request: %v", err)
	}
	if amount != "25000.50" || description != "Kopi susu 2 gelas" {
		t.Errorf("stored amount, description = %q, %q, want 25000.50, Kopi susu 2 gelas", amount, description)
	}
}

// Tanpa deskripsi disimpan NULL, bukan teks kosong (CHECK kolom menolak teks kosong).
func TestCreatePaymentRequest_WithoutDescription(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	_, merchantID := ledgerOwners(t, pool)

	invoice, err := repo.CreatePaymentRequest(t.Context(), domain.PaymentRequestDraft{
		MerchantID:  merchantID,
		Amount:      1_000_000,
		CallbackURL: "https://toko.example/webhook",
		TTL:         24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("CreatePaymentRequest: %v", err)
	}
	if invoice.Description != nil {
		t.Errorf("description = %q, want nil", *invoice.Description)
	}
	if queryBool(t, pool, "SELECT description IS NOT NULL FROM payment_requests WHERE id = $1", invoice.ID) {
		t.Error("description stored as non-NULL, want NULL")
	}
}

// Merchant yang tidak ada ditolak FK, tanpa baris tersimpan.
func TestCreatePaymentRequest_UnknownMerchant(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)

	_, err := repo.CreatePaymentRequest(t.Context(), domain.PaymentRequestDraft{
		MerchantID:  uuid.New(),
		Amount:      1_000_000,
		CallbackURL: "https://toko.example/webhook",
		TTL:         time.Hour,
	})
	assertPgError(t, err, "23503", "payment_requests_merchant_id_fkey")
	if queryBool(t, pool, "SELECT count(*) > 0 FROM payment_requests") {
		t.Error("payment request stored, want none")
	}
}

func TestCreatePaymentRequest_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	pool.Close()

	_, err := repo.CreatePaymentRequest(t.Context(), domain.PaymentRequestDraft{
		MerchantID:  uuid.New(),
		Amount:      1_000_000,
		CallbackURL: "https://toko.example/webhook",
		TTL:         time.Hour,
	})
	if err == nil {
		t.Error("err = nil, want a database error")
	}
}
