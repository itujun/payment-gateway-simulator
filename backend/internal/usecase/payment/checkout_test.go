package payment

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

func TestGetCheckout(t *testing.T) {
	budi := uuid.New()
	sari := uuid.New()
	expiresAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	paidAt := expiresAt.Add(-time.Hour)

	tests := []struct {
		name       string
		status     domain.PaymentRequestStatus
		paidBy     *uuid.UUID
		now        time.Time
		wantStatus domain.PaymentRequestStatus
		wantMine   bool
	}{
		{"pending before expiry", domain.PaymentRequestPending, nil, expiresAt.Add(-time.Microsecond), domain.PaymentRequestPending, false},
		// Scanner belum berjalan: tepat di batas pun sudah tidak bisa dibayar (sama dengan IsExpired).
		{"pending at expiry", domain.PaymentRequestPending, nil, expiresAt, domain.PaymentRequestExpired, false},
		{"pending past expiry", domain.PaymentRequestPending, nil, expiresAt.Add(time.Hour), domain.PaymentRequestExpired, false},
		{"expired", domain.PaymentRequestExpired, nil, expiresAt.Add(time.Hour), domain.PaymentRequestExpired, false},
		// Invoice yang sudah dibayar tetap paid walau batasnya lewat.
		{"paid by me", domain.PaymentRequestPaid, &budi, expiresAt.Add(time.Hour), domain.PaymentRequestPaid, true},
		{"paid by someone else", domain.PaymentRequestPaid, &sari, expiresAt.Add(-time.Minute), domain.PaymentRequestPaid, false},
		{"refunded to me", domain.PaymentRequestRefunded, &budi, expiresAt.Add(time.Hour), domain.PaymentRequestRefunded, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			invoice := domain.PaymentRequest{
				ID:           uuid.New(),
				MerchantID:   merchantID,
				Amount:       2_500_050,
				CallbackURL:  "https://toko.example/webhook",
				Status:       tt.status,
				PaidByUserID: tt.paidBy,
				ExpiresAt:    expiresAt,
			}
			if tt.paidBy != nil {
				invoice.PaidAt = &paidAt
			}
			payments := &fakePayments{found: domain.CheckoutInvoice{Invoice: invoice, MerchantName: "TokoKopi"}}
			svc := NewService(&fakeMerchants{}, payments, Config{})
			svc.now = func() time.Time { return tt.now }

			view, err := svc.GetCheckout(t.Context(), budi, invoice.ID)
			if err != nil {
				t.Fatalf("GetCheckout: %v", err)
			}
			if payments.lookedUp != invoice.ID {
				t.Errorf("looked up %s, want %s", payments.lookedUp, invoice.ID)
			}
			if view.Invoice.Status != tt.wantStatus || view.PaidByMe != tt.wantMine {
				t.Errorf("status, paid by me = %s, %v, want %s, %v", view.Invoice.Status, view.PaidByMe, tt.wantStatus, tt.wantMine)
			}
			if view.MerchantName != "TokoKopi" || view.Invoice.ID != invoice.ID || view.Invoice.Amount != invoice.Amount ||
				view.Invoice.ExpiresAt != expiresAt || view.Invoice.PaidAt != invoice.PaidAt {
				t.Errorf("view = %+v, want the stored invoice of TokoKopi", view)
			}
		})
	}
}

// Error repository diteruskan apa adanya: handler membedakan not found (404) dari error lain (500).
func TestGetCheckout_RepositoryErrors(t *testing.T) {
	for _, want := range []error{domain.ErrPaymentRequestNotFound, errors.New("database down")} {
		t.Run(want.Error(), func(t *testing.T) {
			svc := NewService(&fakeMerchants{}, &fakePayments{foundErr: want}, Config{})
			view, err := svc.GetCheckout(t.Context(), uuid.New(), uuid.New())
			if !errors.Is(err, want) {
				t.Errorf("err = %v, want %v", err, want)
			}
			if view != (CheckoutView{}) {
				t.Errorf("view = %+v, want empty", view)
			}
		})
	}
}

func TestCheckout_ForwardsRequest(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	in := CheckoutInput{UserID: uuid.New(), PaymentID: uuid.New(), ReferenceID: uuid.New()}
	want := domain.Checkout{
		Invoice:      domain.PaymentRequest{ID: in.PaymentID, Status: domain.PaymentRequestPaid},
		ReferenceID:  in.ReferenceID,
		WalletID:     uuid.New(),
		BalanceAfter: 1_500_000,
	}
	payments := &fakePayments{checkoutResult: want}
	paid := &countingNotifier{}
	svc := NewService(&fakeMerchants{}, payments, Config{Paid: paid})
	svc.now = func() time.Time { return now }

	got, err := svc.Checkout(t.Context(), in)
	if err != nil {
		t.Fatalf("Checkout: %v", err)
	}
	if got != want {
		t.Errorf("checkout = %+v, want the repository result %+v", got, want)
	}
	wantReq := domain.CheckoutRequest{PaymentRequestID: in.PaymentID, UserID: in.UserID, ReferenceID: in.ReferenceID, Now: now}
	if payments.checkoutReq == nil || *payments.checkoutReq != wantReq {
		t.Errorf("repository request = %+v, want %+v", payments.checkoutReq, wantReq)
	}
	// Worker webhook dibangunkan sekali setelah pembayaran COMMIT.
	if paid.n != 1 {
		t.Errorf("Paid notified %d times, want 1", paid.n)
	}
}

// Tanpa ReferenceID repository tidak dipanggil: semua pembayaran akan berbagi uuid.Nil.
func TestCheckout_MissingReference(t *testing.T) {
	payments := &fakePayments{}
	paid := &countingNotifier{}
	svc := NewService(&fakeMerchants{}, payments, Config{Paid: paid})

	_, err := svc.Checkout(t.Context(), CheckoutInput{UserID: uuid.New(), PaymentID: uuid.New()})
	if !errors.Is(err, errMissingReference) {
		t.Fatalf("err = %v, want errMissingReference", err)
	}
	if payments.checkoutReq != nil {
		t.Errorf("repository called with %+v, want no call", payments.checkoutReq)
	}
	if paid.n != 0 {
		t.Errorf("Paid notified %d times, want 0", paid.n)
	}
}

// Error repository diteruskan apa adanya, supaya handler (T2.4c) bisa memetakannya ke status HTTP.
func TestCheckout_RepositoryErrors(t *testing.T) {
	dbErr := errors.New("connection refused")
	for _, repoErr := range []error{
		domain.ErrPaymentRequestNotFound,
		domain.ErrPaymentRequestAlreadyPaid,
		domain.ErrPaymentRequestExpired,
		domain.ErrWalletNotFound,
		domain.ErrUserInactive,
		domain.ErrMerchantInactive,
		domain.ErrInsufficientBalance,
		domain.ErrBalanceLimitExceeded,
		domain.ErrReferenceReused,
		dbErr,
	} {
		t.Run(repoErr.Error(), func(t *testing.T) {
			payments := &fakePayments{checkoutErr: fmt.Errorf("checkout: %w", repoErr)}
			paid := &countingNotifier{}
			svc := NewService(&fakeMerchants{}, payments, Config{Paid: paid})

			got, err := svc.Checkout(t.Context(), CheckoutInput{UserID: uuid.New(), PaymentID: uuid.New(), ReferenceID: uuid.New()})
			if !errors.Is(err, repoErr) {
				t.Errorf("err = %v, want %v", err, repoErr)
			}
			if got != (domain.Checkout{}) {
				t.Errorf("checkout = %+v, want empty on error", got)
			}
			// Tidak ada pembayaran, jadi tidak ada event baru untuk dikirim.
			if paid.n != 0 {
				t.Errorf("Paid notified %d times, want 0", paid.n)
			}
		})
	}
}

// countingNotifier menghitung berapa kali dibunyikan.
type countingNotifier struct{ n int }

func (c *countingNotifier) Notify() { c.n++ }
