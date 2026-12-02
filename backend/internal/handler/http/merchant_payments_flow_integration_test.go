//go:build integration

package httphandler

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Test di file ini membaca daftar invoice dashboard merchant lewat GET /api/v1/merchant/payments, dari
// request HTTP sampai PostgreSQL asli. Yang dibuktikan: hanya invoice milik pemanggil, urutan terbaru
// dulu, cursor membawa ke halaman berikutnya tanpa baris ganda, status efektif, dan event webhook
// terbaru per invoice dari outbox.

// flowMerchantPayment dan flowMerchantPaymentPage dibaca lewat struct lokal, supaya nama field yang
// berubah ketahuan.
type flowMerchantPayment struct {
	PaymentID     string  `json:"payment_id"`
	Amount        string  `json:"amount"`
	Status        string  `json:"status"`
	PaidAt        *string `json:"paid_at"`
	CheckoutURL   *string `json:"checkout_url"`
	LatestWebhook *struct {
		EventType    string `json:"event_type"`
		Status       string `json:"status"`
		AttemptCount int    `json:"attempt_count"`
	} `json:"latest_webhook"`
}

type flowMerchantPaymentPage struct {
	Data       []flowMerchantPayment `json:"data"`
	NextCursor *string               `json:"next_cursor"`
}

func TestMerchantPaymentsFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	kedai := flow.merchant("kedai@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "50000.00")

	// Empat keadaan invoice. C dibuat lewat batas tanpa scanner, jadi created_at-nya mundur satu jam.
	paid := flow.paidInvoice(toko, budi, "10000.00")
	pending := flow.invoice(toko, "5000.00")
	expired := flow.invoice(toko, "3000.00")
	flow.moveIntoPast(expired)
	refunded := flow.paidInvoice(toko, budi, "2000.00")
	flow.expect(flow.sendRefund(refundAPIPath(refunded), toko.apiKey, "r-1", ""), http.StatusCreated, "refund")
	// Invoice toko lain tidak boleh ikut.
	flow.invoice(kedai, "99000.00")

	// Halaman 1 (limit 2): yang terbaru dulu.
	first := flow.merchantPayments(toko, url.Values{"limit": {"2"}}, "page 1")
	expectPaymentIDs(t, first, "page 1", refunded, pending)
	if first.NextCursor == nil {
		t.Fatal("page 1: next_cursor = null, want a cursor")
	}
	// Halaman 2 lewat cursor: sisa invoice, tanpa yang sudah tampil, lalu halaman terakhir.
	second := flow.merchantPayments(toko, url.Values{"limit": {"2"}, "cursor": {*first.NextCursor}}, "page 2")
	expectPaymentIDs(t, second, "page 2", paid, expired)
	if second.NextCursor != nil {
		t.Errorf("page 2: next_cursor = %q, want null on the last page", *second.NextCursor)
	}

	byID := map[string]flowMerchantPayment{}
	for _, p := range append(first.Data, second.Data...) {
		byID[p.PaymentID] = p
	}
	// Event outbox belum dikirim (worker tidak berjalan di test alur), jadi masih pending tanpa percobaan.
	for _, tt := range []struct {
		name, id, status, event string
	}{
		{"refunded", refunded, "refunded", "refund.succeeded"},
		{"paid", paid, "paid", "payment.succeeded"},
		{"pending", pending, "pending", ""},
		// Baris di database masih pending; daftar menampilkan status efektif.
		{"expired", expired, "expired", ""},
	} {
		p := byID[tt.id]
		if p.Status != tt.status {
			t.Errorf("%s: status = %q, want %q", tt.name, p.Status, tt.status)
		}
		switch {
		case tt.event == "" && p.LatestWebhook != nil:
			t.Errorf("%s: latest_webhook = %+v, want null", tt.name, *p.LatestWebhook)
		case tt.event != "" && (p.LatestWebhook == nil || p.LatestWebhook.EventType != tt.event ||
			p.LatestWebhook.Status != "pending" || p.LatestWebhook.AttemptCount != 0):
			t.Errorf("%s: latest_webhook = %+v, want %s pending with 0 attempts", tt.name, p.LatestWebhook, tt.event)
		}
		if p.CheckoutURL == nil || *p.CheckoutURL != flowPublicAppURL+"/pay/"+tt.id {
			t.Errorf("%s: checkout_url = %v, want the checkout page of %s", tt.name, p.CheckoutURL, tt.id)
		}
	}
	if p := byID[paid]; p.Amount != "10000.00" || p.PaidAt == nil || !strings.HasSuffix(*p.PaidAt, "Z") {
		t.Errorf("paid invoice = %+v, want amount 10000.00 and a UTC paid_at", p)
	}
	flow.expectInvoiceStatus(expired, "pending")

	// Merchant lain hanya melihat invoice-nya sendiri.
	if other := flow.merchantPayments(kedai, nil, "kedai"); len(other.Data) != 1 {
		t.Errorf("kedai sees %d invoices, want only its own 1", len(other.Data))
	}
}

func TestMerchantPaymentsFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")

	for _, tt := range []struct {
		name, credential, query string
		status                  int
		code                    string
	}{
		{"limit zero", toko.access, "?limit=0", http.StatusBadRequest, "VALIDATION_ERROR"},
		{"broken cursor", toko.access, "?cursor=" + uuid.NewString(), http.StatusBadRequest, "VALIDATION_ERROR"},
		{"api key", toko.apiKey, "", http.StatusUnauthorized, "UNAUTHORIZED"},
		{"user token", budi.access, "", http.StatusForbidden, "FORBIDDEN"},
	} {
		rec := flow.send(call{method: http.MethodGet, path: merchantPaymentsPath + tt.query, accessToken: tt.credential})
		flow.expectRejected(rec, tt.status, tt.code, tt.name)
	}

	flow.setActive(toko.userID, false)
	rec := flow.send(call{method: http.MethodGet, path: merchantPaymentsPath, accessToken: toko.access})
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "disabled account")
}

// merchantPayments membaca satu halaman daftar invoice dan mewajibkan 200 + no-store.
func (f authFlow) merchantPayments(m flowMerchant, query url.Values, step string) flowMerchantPaymentPage {
	f.t.Helper()
	path := merchantPaymentsPath
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	rec := f.send(call{method: http.MethodGet, path: path, accessToken: m.access})
	f.expect(rec, http.StatusOK, step)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Errorf("%s: Cache-Control = %q, want no-store", step, got)
	}
	return decode[flowMerchantPaymentPage](f.t, rec)
}

func expectPaymentIDs(t *testing.T, page flowMerchantPaymentPage, step string, want ...string) {
	t.Helper()
	got := make([]string, len(page.Data))
	for i, p := range page.Data {
		got[i] = p.PaymentID
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s: payments = %v, want %v", step, got, want)
	}
}
