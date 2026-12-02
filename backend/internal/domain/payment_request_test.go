package domain

import (
	"testing"
	"time"
)

func TestPaymentRequest_IsExpired(t *testing.T) {
	expiresAt := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	before := expiresAt.Add(-time.Nanosecond)
	after := expiresAt.Add(time.Hour)

	tests := []struct {
		name   string
		status PaymentRequestStatus
		now    time.Time
		want   bool
	}{
		{"pending before expiry", PaymentRequestPending, before, false},
		// ExpiresAt eksklusif: tepat di batas waktu invoice sudah tidak bisa dibayar.
		{"pending at expiry", PaymentRequestPending, expiresAt, true},
		// Scanner belum sempat mengubah status, tetapi waktunya sudah habis.
		{"pending after expiry", PaymentRequestPending, after, true},
		{"expired", PaymentRequestExpired, before, true},
		// Invoice yang sudah dibayar tidak pernah kedaluwarsa, walaupun batas waktunya lewat.
		{"paid after expiry", PaymentRequestPaid, after, false},
		{"refunded after expiry", PaymentRequestRefunded, after, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := PaymentRequest{Status: tt.status, ExpiresAt: expiresAt}
			if got := p.IsExpired(tt.now); got != tt.want {
				t.Errorf("IsExpired(%v) with status %q = %v, want %v", tt.now, tt.status, got, tt.want)
			}
			// StatusAt mengikuti IsExpired: kedaluwarsa = expired, selain itu status apa adanya.
			want := tt.status
			if tt.want {
				want = PaymentRequestExpired
			}
			if got := p.StatusAt(tt.now); got != want {
				t.Errorf("StatusAt(%v) with status %q = %q, want %q", tt.now, tt.status, got, want)
			}
		})
	}
}
