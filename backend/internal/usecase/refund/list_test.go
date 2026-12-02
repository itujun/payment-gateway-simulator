package refund

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

var listNow = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// merchantRefund membuat satu baris riwayat yang diproses minutesAgo menit sebelum listNow.
func merchantRefund(status domain.RefundStatus, minutesAgo int) domain.MerchantRefund {
	return domain.MerchantRefund{Refund: domain.Refund{
		ID:        uuid.New(),
		Status:    status,
		CreatedAt: listNow.Add(-time.Duration(minutesAgo) * time.Minute),
	}}
}

func TestListForMerchant(t *testing.T) {
	rows := []domain.MerchantRefund{
		merchantRefund(domain.RefundSucceeded, 1),
		// Refund failed ikut tampil apa adanya: sudah dicoba dan tercatat, sama seperti succeeded.
		merchantRefund(domain.RefundFailed, 2),
		merchantRefund(domain.RefundFailed, 3),
		// Baris tambahan dari limit + 1: tanda masih ada halaman berikutnya, tidak ikut dikembalikan.
		merchantRefund(domain.RefundSucceeded, 4),
	}
	rows[0].PaymentDescription = new("Kopi susu 2 gelas")
	merchants := &fakeMerchants{merchant: tokoKopi}
	refunds := &fakeRefunds{listResult: rows}
	cursor := domain.Cursor{CreatedAt: listNow.Add(-time.Hour), ID: uuid.New()}

	page, err := NewService(merchants, refunds, nil).ListForMerchant(t.Context(), ListForMerchantInput{
		MerchantUserID: tokoKopi.UserID, Limit: "3", Cursor: keyset.Encode(cursor),
	})
	if err != nil {
		t.Fatalf("ListForMerchant: %v", err)
	}
	// Merchant dari pemilik token; repository menerima ID merchant, cursor, dan limit + 1.
	if merchants.userID != tokoKopi.UserID || refunds.listCall == nil || refunds.listCall.merchantID != tokoKopi.ID {
		t.Fatalf("looked up user %s, listed %+v; want user %s and merchant %s", merchants.userID, refunds.listCall, tokoKopi.UserID, tokoKopi.ID)
	}
	if got := refunds.listCall.page; got.Limit != 4 || got.Cursor == nil || got.Cursor.ID != cursor.ID || !got.Cursor.CreatedAt.Equal(cursor.CreatedAt) {
		t.Errorf("page filter = %+v, want limit 4 and the decoded cursor %+v", got, cursor)
	}

	if len(page.Refunds) != 3 {
		t.Fatalf("got %d refunds, want 3", len(page.Refunds))
	}
	for i, got := range page.Refunds {
		if got.Refund.ID != rows[i].Refund.ID || got.Refund.Status != rows[i].Refund.Status {
			t.Errorf("refund %d = %s %s, want %s %s", i, got.Refund.ID, got.Refund.Status, rows[i].Refund.ID, rows[i].Refund.Status)
		}
	}
	if d := page.Refunds[0].PaymentDescription; d == nil || *d != "Kopi susu 2 gelas" {
		t.Errorf("payment description = %v, want the repository value", d)
	}
	next, err := keyset.Decode(page.NextCursor)
	if err != nil || next.ID != rows[2].Refund.ID || !next.CreatedAt.Equal(rows[2].Refund.CreatedAt) {
		t.Errorf("next cursor = %+v, %v, want the position of the last returned refund %s", next, err, rows[2].Refund.ID)
	}
	if refunds.req != nil {
		t.Errorf("RefundPayment called with %+v, want a read-only list", refunds.req)
	}
}

// Tanpa limit dan cursor: halaman pertama berukuran default, dan halaman terakhir tanpa next cursor.
func TestListForMerchant_Defaults(t *testing.T) {
	refunds := &fakeRefunds{listResult: []domain.MerchantRefund{merchantRefund(domain.RefundFailed, 1)}}

	page, err := NewService(&fakeMerchants{merchant: tokoKopi}, refunds, nil).ListForMerchant(t.Context(), ListForMerchantInput{MerchantUserID: tokoKopi.UserID})
	if err != nil {
		t.Fatalf("ListForMerchant: %v", err)
	}
	if got := refunds.listCall.page; got.Limit != keyset.DefaultLimit+1 || got.Cursor != nil {
		t.Errorf("page filter = %+v, want limit %d without cursor", got, keyset.DefaultLimit+1)
	}
	if len(page.Refunds) != 1 || page.NextCursor != "" {
		t.Errorf("page = %+v, want one refund and no next cursor", page)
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
			merchants := &fakeMerchants{merchant: tokoKopi}
			refunds := &fakeRefunds{}
			page, err := NewService(merchants, refunds, nil).ListForMerchant(t.Context(), tt.in)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if page.Refunds != nil || merchants.lookups != 0 || refunds.listCall != nil {
				t.Errorf("page %+v, lookups %d, listed %v; want nothing read", page, merchants.lookups, refunds.listCall)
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
		// Riwayat tidak boleh dibaca sebelum merchant dan status akun dipastikan.
		{name: "not a merchant", merchant: domain.ErrMerchantNotFound, want: domain.ErrMerchantNotFound},
		{name: "disabled account", merchant: domain.ErrUserInactive, want: domain.ErrUserInactive},
		{name: "database error on merchant", merchant: errDB, want: errDB},
		{name: "database error on list", list: errDB, want: errDB, wantListed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			refunds := &fakeRefunds{listErr: tt.list}
			svc := NewService(&fakeMerchants{merchant: tokoKopi, err: tt.merchant}, refunds, nil)

			page, err := svc.ListForMerchant(t.Context(), ListForMerchantInput{MerchantUserID: tokoKopi.UserID})
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if page.Refunds != nil || page.NextCursor != "" {
				t.Errorf("page = %+v, want zero value", page)
			}
			if listed := refunds.listCall != nil; listed != tt.wantListed {
				t.Errorf("listed = %v, want %v", listed, tt.wantListed)
			}
		})
	}
}
