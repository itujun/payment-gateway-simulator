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
