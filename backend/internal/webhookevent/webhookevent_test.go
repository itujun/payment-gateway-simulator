package webhookevent

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

func paidInvoice() domain.PaymentRequest {
	// Jam WIB: paid_at harus tetap dikirim dalam UTC.
	paidAt := time.Date(2026, 12, 1, 17, 30, 5, 123456000, time.FixedZone("WIB", 7*60*60))
	return domain.PaymentRequest{
		ID:           uuid.MustParse("019adf2e-0000-7000-8000-000000000001"),
		MerchantID:   uuid.MustParse("019adf2e-0000-7000-8000-000000000002"),
		Amount:       1_000_050,
		Description:  new("Kopi susu 2 gelas"),
		CallbackURL:  "https://toko.example/webhook",
		Status:       domain.PaymentRequestPaid,
		PaidByUserID: new(uuid.MustParse("019adf2e-0000-7000-8000-000000000003")),
		PaidAt:       &paidAt,
	}
}

func TestPaymentSucceeded(t *testing.T) {
	// Kontrak dengan merchant ditulis literal: mengganti nama field atau format nominal/waktu
	// harus disengaja, bukan efek samping. Pembayar dan callback_url tidak ikut dikirim.
	const want = `{"payment_id":"019adf2e-0000-7000-8000-000000000001",` +
		`"merchant_id":"019adf2e-0000-7000-8000-000000000002",` +
		`"amount":"10000.50","currency":"IDR","status":"paid",` +
		`"description":"Kopi susu 2 gelas","paid_at":"2026-12-01T10:30:05.123456Z"}`

	got, err := PaymentSucceeded(paidInvoice())
	if err != nil {
		t.Fatalf("PaymentSucceeded: %v", err)
	}
	if string(got) != want {
		t.Errorf("payload =\n%s\nwant\n%s", got, want)
	}
}

func TestPaymentSucceeded_WithoutDescription(t *testing.T) {
	p := paidInvoice()
	p.Description = nil

	got, err := PaymentSucceeded(p)
	if err != nil {
		t.Fatalf("PaymentSucceeded: %v", err)
	}
	const want = `{"payment_id":"019adf2e-0000-7000-8000-000000000001",` +
		`"merchant_id":"019adf2e-0000-7000-8000-000000000002",` +
		`"amount":"10000.50","currency":"IDR","status":"paid",` +
		`"description":null,"paid_at":"2026-12-01T10:30:05.123456Z"}`
	if string(got) != want {
		t.Errorf("payload =\n%s\nwant\n%s", got, want)
	}
}

// Event payment.succeeded untuk invoice yang belum dibayar berarti bug di pemanggil.
func TestPaymentSucceeded_RejectsUnpaidInvoice(t *testing.T) {
	tests := map[string]func(*domain.PaymentRequest){
		"pending": func(p *domain.PaymentRequest) {
			p.Status, p.PaidAt, p.PaidByUserID = domain.PaymentRequestPending, nil, nil
		},
		"paid without time": func(p *domain.PaymentRequest) { p.PaidAt = nil },
		"refunded":          func(p *domain.PaymentRequest) { p.Status = domain.PaymentRequestRefunded },
		"expired":           func(p *domain.PaymentRequest) { p.Status = domain.PaymentRequestExpired },
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			p := paidInvoice()
			edit(&p)
			if got, err := PaymentSucceeded(p); err == nil {
				t.Errorf("PaymentSucceeded = %s, want an error", got)
			}
		})
	}
}

func TestEnvelope(t *testing.T) {
	id := uuid.MustParse("019adf2e-0000-7000-8000-0000000000e1")
	createdAt := time.Date(2026, 12, 1, 17, 30, 5, 123456000, time.FixedZone("WIB", 7*60*60))
	// Data apa adanya dari kolom JSONB: berspasi dan urutan field versi PostgreSQL.
	data := []byte(`{"amount": "10000.50", "status": "paid"}`)

	got, err := Envelope(id, domain.WebhookPaymentSucceeded, createdAt, data)
	if err != nil {
		t.Fatalf("Envelope: %v", err)
	}
	// Data ikut dirapatkan (tanpa spasi), tetapi isinya dan urutannya tidak berubah.
	const want = `{"id":"019adf2e-0000-7000-8000-0000000000e1","type":"payment.succeeded",` +
		`"created_at":"2026-12-01T10:30:05.123456Z","data":{"amount":"10000.50","status":"paid"}}`
	if string(got) != want {
		t.Errorf("envelope =\n%s\nwant\n%s", got, want)
	}
}

func TestEnvelope_RejectsDataThatIsNotAnObject(t *testing.T) {
	for _, data := range []string{``, `{rusak`, `null`, `[1,2]`, `"paid"`, `10`} {
		if got, err := Envelope(uuid.New(), domain.WebhookPaymentSucceeded, time.Now(), []byte(data)); err == nil {
			t.Errorf("Envelope(%q) = %s, want an error", data, got)
		}
	}
}

func succeededRefund() domain.Refund {
	// Jam WIB: processed_at harus tetap dikirim dalam UTC.
	createdAt := time.Date(2026, 12, 2, 9, 15, 0, 500000000, time.FixedZone("WIB", 7*60*60))
	return domain.Refund{
		ID:               uuid.MustParse("019adf2e-0000-7000-8000-0000000000f1"),
		PaymentRequestID: uuid.MustParse("019adf2e-0000-7000-8000-000000000001"),
		MerchantID:       uuid.MustParse("019adf2e-0000-7000-8000-000000000002"),
		Amount:           1_000_050,
		Status:           domain.RefundSucceeded,
		Reason:           new("Stok habis"),
		ReferenceID:      uuid.MustParse("019adf2e-0000-7000-8000-0000000000f2"),
		CreatedAt:        createdAt,
	}
}

func TestRefund(t *testing.T) {
	// Kontrak dengan merchant ditulis literal, seperti payment.succeeded. reference_id tidak dikirim.
	tests := []struct {
		name     string
		edit     func(*domain.Refund)
		wantType domain.WebhookEventType
		want     string
	}{
		{"succeeded", func(*domain.Refund) {}, domain.WebhookRefundSucceeded,
			`{"refund_id":"019adf2e-0000-7000-8000-0000000000f1",` +
				`"payment_id":"019adf2e-0000-7000-8000-000000000001",` +
				`"merchant_id":"019adf2e-0000-7000-8000-000000000002",` +
				`"amount":"10000.50","currency":"IDR","status":"succeeded","failure_code":null,` +
				`"reason":"Stok habis","processed_at":"2026-12-02T02:15:00.5Z"}`},
		{"failed without reason", func(r *domain.Refund) {
			r.Status, r.FailureCode, r.Reason = domain.RefundFailed, new(domain.RefundInsufficientMerchantBalance), nil
		}, domain.WebhookRefundFailed,
			`{"refund_id":"019adf2e-0000-7000-8000-0000000000f1",` +
				`"payment_id":"019adf2e-0000-7000-8000-000000000001",` +
				`"merchant_id":"019adf2e-0000-7000-8000-000000000002",` +
				`"amount":"10000.50","currency":"IDR","status":"failed",` +
				`"failure_code":"insufficient_merchant_balance",` +
				`"reason":null,"processed_at":"2026-12-02T02:15:00.5Z"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := succeededRefund()
			tt.edit(&r)
			typ, got, err := Refund(r)
			if err != nil {
				t.Fatalf("Refund: %v", err)
			}
			if typ != tt.wantType {
				t.Errorf("type = %s, want %s", typ, tt.wantType)
			}
			if string(got) != tt.want {
				t.Errorf("payload =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// Status dan kode kegagalan yang tidak berpasangan berarti bug di pemanggil.
func TestRefund_RejectsMismatchedStatus(t *testing.T) {
	tests := map[string]func(*domain.Refund){
		"succeeded with failure code": func(r *domain.Refund) { r.FailureCode = new(domain.RefundWalletBalanceLimit) },
		"failed without failure code": func(r *domain.Refund) { r.Status = domain.RefundFailed },
		"unknown status":              func(r *domain.Refund) { r.Status = "pending" },
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			r := succeededRefund()
			edit(&r)
			if typ, got, err := Refund(r); err == nil {
				t.Errorf("Refund = %s %s, want an error", typ, got)
			}
		})
	}
}
