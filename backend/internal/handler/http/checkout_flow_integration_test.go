//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Test di file ini membuka halaman bayar (GET /api/v1/payments/:id) untuk invoice yang dibuat
// merchant lewat Payment API, sampai PostgreSQL asli. Yang dibuktikan: user mana pun yang memegang
// tautan bisa melihat invoice, status ditampilkan efektif walau scanner belum berjalan, dan
// paid_by_me mengikuti pemilik access token.

// flowCheckout dibaca lewat struct lokal, bukan checkoutPaymentResponse, supaya nama field yang
// berubah ketahuan.
type flowCheckout struct {
	PaymentID    string  `json:"payment_id"`
	MerchantName string  `json:"merchant_name"`
	Amount       string  `json:"amount"`
	Currency     string  `json:"currency"`
	Description  *string `json:"description"`
	Status       string  `json:"status"`
	ExpiresAt    string  `json:"expires_at"`
	PaidAt       *string `json:"paid_at"`
	PaidByMe     bool    `json:"paid_by_me"`
}

func TestCheckoutPageFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	created := decode[flowPayment](t, flow.sendPayment(paymentAPIPath, toko.apiKey, "order-1",
		`{"amount":"25000.50","description":"Kopi susu 2 gelas","callback_url":"https://toko.example/webhook","expires_in":900}`))
	flow.register("budi@example.com")
	budi := flow.login("budi@example.com")
	flow.register("sari@example.com")
	sari := flow.login("sari@example.com")

	// 1. Budi membuka tautan dari TokoKopi: data invoice tanpa detail integrasi merchant.
	rec := flow.checkoutPage(budi.access, created.PaymentID)
	flow.expect(rec, http.StatusOK, "1. open invoice")
	for _, hidden := range []string{"callback_url", "merchant_id", "toko.example"} {
		if strings.Contains(rec.Body.String(), hidden) {
			t.Errorf("1. body contains %q, want merchant integration details hidden: %s", hidden, rec.Body.String())
		}
	}
	page := decode[flowCheckout](t, rec)
	if page.PaymentID != created.PaymentID || page.MerchantName != "TokoKopi" || page.Amount != "25000.50" ||
		page.Currency != "IDR" || page.Description == nil || *page.Description != "Kopi susu 2 gelas" ||
		page.Status != "pending" || page.ExpiresAt != created.ExpiresAt || page.PaidAt != nil || page.PaidByMe {
		t.Errorf("1. page = %+v, want TokoKopi's pending invoice of 25000.50", page)
	}

	// 2. Invoice dibayar Budi (lewat SQL: checkout baru ada di T2.4). Budi melihat paid_by_me,
	//    Sari melihat invoice yang sama sudah dibayar orang lain.
	_, err := flow.pool.Exec(t.Context(), `
		UPDATE payment_requests SET status = 'paid', paid_at = now(), paid_by_user_id = $2
		WHERE id = $1`, created.PaymentID, budi.user.ID)
	if err != nil {
		t.Fatalf("mark invoice paid: %v", err)
	}
	mine := decode[flowCheckout](t, flow.checkoutPage(budi.access, created.PaymentID))
	if mine.Status != "paid" || !mine.PaidByMe || mine.PaidAt == nil || !strings.HasSuffix(*mine.PaidAt, "Z") {
		t.Errorf("2. budi's page = %+v, want paid by me with a UTC paid_at", mine)
	}
	other := decode[flowCheckout](t, flow.checkoutPage(sari.access, created.PaymentID))
	if other.Status != "paid" || other.PaidByMe {
		t.Errorf("2. sari's page = %+v, want paid, not by her", other)
	}
}

// Invoice pending yang sudah lewat batas ditampilkan expired, walau baris di database masih pending.
func TestCheckoutPageFlow_ExpiredBeforeScanner(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	created := decode[flowPayment](t, flow.sendPayment(paymentAPIPath, toko.apiKey, "order-1",
		`{"amount":"10000","callback_url":"https://toko.example/webhook","expires_in":300}`))
	flow.register("budi@example.com")
	budi := flow.login("budi@example.com")

	_, err := flow.pool.Exec(t.Context(), `
		UPDATE payment_requests
		SET created_at = now() - interval '1 hour', expires_at = now() - interval '1 second'
		WHERE id = $1`, created.PaymentID)
	if err != nil {
		t.Fatalf("move invoice into the past: %v", err)
	}

	page := decode[flowCheckout](t, flow.checkoutPage(budi.access, created.PaymentID))
	if page.Status != "expired" {
		t.Errorf("status = %s, want expired", page.Status)
	}
	var stored string
	if err := flow.pool.QueryRow(t.Context(), "SELECT status FROM payment_requests WHERE id = $1", created.PaymentID).Scan(&stored); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if stored != "pending" {
		t.Errorf("stored status = %s, want pending (opening the page must not change the row)", stored)
	}
}

func TestCheckoutPageFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	created := decode[flowPayment](t, flow.sendPayment(paymentAPIPath, toko.apiKey, "order-1",
		`{"amount":"10000","callback_url":"https://toko.example/webhook"}`))
	flow.register("budi@example.com")
	budi := flow.login("budi@example.com")

	rec := flow.checkoutPage(budi.access, uuid.NewString())
	flow.expectRejected(rec, http.StatusNotFound, "PAYMENT_NOT_FOUND", "unknown invoice")
	rec = flow.checkoutPage(budi.access, "not-a-uuid")
	flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", "malformed id")
	// Halaman bayar untuk role user: merchant (termasuk pemilik invoice) ditolak, dan API key
	// bukan access token.
	rec = flow.checkoutPage(toko.access, created.PaymentID)
	flow.expectRejected(rec, http.StatusForbidden, "FORBIDDEN", "merchant token")
	rec = flow.checkoutPage(toko.apiKey, created.PaymentID)
	flow.expectRejected(rec, http.StatusUnauthorized, "UNAUTHORIZED", "api key")
}

func (f authFlow) checkoutPage(credential, paymentID string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.send(call{method: http.MethodGet, path: "/api/v1/payments/" + paymentID, accessToken: credential})
}
