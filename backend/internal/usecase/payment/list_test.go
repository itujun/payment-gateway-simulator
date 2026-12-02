package payment

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

var listNow = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// merchantInvoice membuat satu baris daftar yang dibuat minutesAgo menit sebelum listNow dan berlaku
// sampai expiresIn dari listNow (negatif = sudah lewat).
func merchantInvoice(status domain.PaymentRequestStatus, minutesAgo int, expiresIn time.Duration) domain.MerchantPaymentRequest {
	return domain.MerchantPaymentRequest{Invoice: domain.PaymentRequest{
		ID:        uuid.New(),
		Status:    status,
		CreatedAt: listNow.Add(-time.Duration(minutesAgo) * time.Minute),
		ExpiresAt: listNow.Add(expiresIn),
	}}
}

func TestListForMerchant(t *testing.T) {
	toko := tokoKopi(nil)
	delivered := &domain.WebhookSummary{EventType: domain.WebhookPaymentSucceeded, Status: domain.WebhookDelivered, AttemptCount: 1}
	rows := []domain.MerchantPaymentRequest{
		merchantInvoice(domain.PaymentRequestPending, 1, time.Hour),
		// Scanner belum berjalan: tepat di batas pun sudah expired (sama dengan IsExpired).
		merchantInvoice(domain.PaymentRequestPending, 2, 0),
		merchantInvoice(domain.PaymentRequestPaid, 3, -time.Hour),
		// Baris tambahan dari limit + 1: tanda masih ada halaman berikutnya, tidak ikut dikembalikan.
		merchantInvoice(domain.PaymentRequestPending, 4, -time.Hour),
	}
	rows[2].LatestWebhook = delivered
	merchants := &fakeMerchants{merchant: toko}
	payments := &fakePayments{listResult: rows}
	svc := NewService(merchants, payments, Config{})
	svc.now = func() time.Time { return listNow }
	cursor := domain.Cursor{CreatedAt: listNow.Add(-time.Hour), ID: uuid.New()}
	userID := uuid.New()

	page, err := svc.ListForMerchant(t.Context(), ListForMerchantInput{MerchantUserID: userID, Limit: "3", Cursor: keyset.Encode(cursor)})
	if err != nil {
		t.Fatalf("ListForMerchant: %v", err)
	}
	// Merchant dari pemilik token; repository menerima ID merchant, cursor, dan limit + 1.
	if merchants.userID != userID || payments.listCall == nil || payments.listCall.merchantID != toko.ID {
		t.Fatalf("looked up user %s, listed %+v; want user %s and merchant %s", merchants.userID, payments.listCall, userID, toko.ID)
	}
	if got := payments.listCall.page; got.Limit != 4 || got.Cursor == nil || got.Cursor.ID != cursor.ID || !got.Cursor.CreatedAt.Equal(cursor.CreatedAt) {
		t.Errorf("page filter = %+v, want limit 4 and the decoded cursor %+v", got, cursor)
	}

	wantStatus := []domain.PaymentRequestStatus{domain.PaymentRequestPending, domain.PaymentRequestExpired, domain.PaymentRequestPaid}
	if len(page.Payments) != len(wantStatus) {
		t.Fatalf("got %d payments, want %d", len(page.Payments), len(wantStatus))
	}
	for i, want := range wantStatus {
		if got := page.Payments[i]; got.Invoice.ID != rows[i].Invoice.ID || got.Invoice.Status != want {
			t.Errorf("payment %d = %s %s, want %s %s", i, got.Invoice.ID, got.Invoice.Status, rows[i].Invoice.ID, want)
		}
	}
	if page.Payments[2].LatestWebhook != delivered {
		t.Errorf("latest webhook = %+v, want the repository value %+v", page.Payments[2].LatestWebhook, delivered)
	}
	next, err := keyset.Decode(page.NextCursor)
	if err != nil || next.ID != rows[2].Invoice.ID {
		t.Errorf("next cursor = %+v, %v, want the position of the last returned invoice %s", next, err, rows[2].Invoice.ID)
	}
}

// Tanpa limit dan cursor: halaman pertama berukuran default, dan halaman terakhir tanpa next cursor.
func TestListForMerchant_Defaults(t *testing.T) {
	payments := &fakePayments{listResult: []domain.MerchantPaymentRequest{merchantInvoice(domain.PaymentRequestPaid, 1, time.Hour)}}
	svc := NewService(&fakeMerchants{merchant: tokoKopi(nil)}, payments, Config{})

	page, err := svc.ListForMerchant(t.Context(), ListForMerchantInput{MerchantUserID: uuid.New()})
	if err != nil {
		t.Fatalf("ListForMerchant: %v", err)
	}
	if got := payments.listCall.page; got.Limit != keyset.DefaultLimit+1 || got.Cursor != nil {
		t.Errorf("page filter = %+v, want limit %d without cursor", got, keyset.DefaultLimit+1)
	}
	if len(page.Payments) != 1 || page.NextCursor != "" {
		t.Errorf("page = %+v, want one payment and no next cursor", page)
	}
}

// Query yang tidak sah ditolak sebelum database disentuh, bahkan sebelum merchant dicari.
func TestListForMerchant_RejectsBeforeRepository(t *testing.T) {
	tests := []struct {
		name string
		in   ListForMerchantInput
		want error
	}{
		{"limit zero", ListForMerchantInput{Limit: "0"}, domain.ErrInvalidPageLimit},
		{"limit above max", ListForMerchantInput{Limit: "101"}, domain.ErrInvalidPageLimit},
		{"limit not a number", ListForMerchantInput{Limit: "all"}, domain.ErrInvalidPageLimit},
		{"cursor not base64", ListForMerchantInput{Cursor: "!!!"}, domain.ErrInvalidCursor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merchants := &fakeMerchants{merchant: tokoKopi(nil)}
			payments := &fakePayments{}
			page, err := NewService(merchants, payments, Config{}).ListForMerchant(t.Context(), tt.in)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if page.Payments != nil || merchants.lookups != 0 || payments.listCall != nil {
				t.Errorf("page %+v, lookups %d, listed %v; want nothing read", page, merchants.lookups, payments.listCall)
			}
		})
	}
}

func TestListForMerchant_Errors(t *testing.T) {
	errDB := errors.New("connection refused")
	tests := []struct {
		name       string
		merchant   error
		list       error
		want       error
		wantListed bool
	}{
		// Daftar tidak boleh dibaca sebelum merchant dan status akun dipastikan.
		{name: "not a merchant", merchant: domain.ErrMerchantNotFound, want: domain.ErrMerchantNotFound},
		{name: "disabled account", merchant: domain.ErrUserInactive, want: domain.ErrUserInactive},
		{name: "database error on merchant", merchant: errDB, want: errDB},
		{name: "database error on list", list: errDB, want: errDB, wantListed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payments := &fakePayments{listErr: tt.list}
			svc := NewService(&fakeMerchants{merchant: tokoKopi(nil), err: tt.merchant}, payments, Config{})

			page, err := svc.ListForMerchant(t.Context(), ListForMerchantInput{MerchantUserID: uuid.New()})
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if page.Payments != nil || page.NextCursor != "" {
				t.Errorf("page = %+v, want zero value", page)
			}
			if listed := payments.listCall != nil; listed != tt.wantListed {
				t.Errorf("listed = %v, want %v", listed, tt.wantListed)
			}
		})
	}
}
