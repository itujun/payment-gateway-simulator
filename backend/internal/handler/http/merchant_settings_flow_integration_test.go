//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Test di file ini membaca profil merchant dan mengganti callback default lewat dashboard, dari
// request HTTP sampai PostgreSQL asli. Yang dibuktikan: profil memuat saldo dan prefix key yang
// sebenarnya, callback default dipakai invoice baru tanpa callback_url, dan invoice lama tetap
// memakai callback yang tersimpan saat dibuat.

const (
	merchantProfilePath = "/api/v1/merchant/profile"
	callbackURLPath     = "/api/v1/merchant/callback-url"
)

// flowMerchantProfile dibaca lewat struct lokal, bukan merchantProfileResponse, supaya nama field
// yang berubah ketahuan.
type flowMerchantProfile struct {
	MerchantID   string  `json:"merchant_id"`
	BusinessName string  `json:"business_name"`
	CallbackURL  *string `json:"callback_url"`
	APIKeyPrefix string  `json:"api_key_prefix"`
	Balance      string  `json:"balance"`
	Currency     string  `json:"currency"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}

func TestMerchantSettingsFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "25000.00")

	// 1. Merchant baru: belum punya callback default, saldo nol, prefix sesuai key dari register.
	profile := flow.profile(toko, "1. new merchant")
	if profile.MerchantID != flow.merchantIDOf(toko) || profile.BusinessName != "TokoKopi" || profile.CallbackURL != nil ||
		profile.Balance != "0.00" || profile.Currency != "IDR" || !strings.HasPrefix(toko.apiKey, profile.APIKeyPrefix) ||
		len(profile.APIKeyPrefix) >= len(toko.apiKey) || !strings.HasSuffix(profile.UpdatedAt, "Z") {
		t.Errorf("1. profile = %+v, want TokoKopi without callback, balance 0.00, and a prefix of its API key", profile)
	}
	rec := flow.sendPayment(paymentAPIPath, toko.apiKey, uuid.NewString(), `{"amount":"10000.00"}`)
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "CALLBACK_URL_REQUIRED", "1. invoice without any callback")

	// 2. Callback default diatur: invoice tanpa callback_url memakainya.
	updated := flow.setCallbackURL(toko, " https://toko.example/webhook ", "2. set callback")
	if updated.CallbackURL == nil || *updated.CallbackURL != "https://toko.example/webhook" ||
		!parseFlowTime(t, updated.UpdatedAt).After(parseFlowTime(t, profile.UpdatedAt)) {
		t.Errorf("2. profile = %+v, want the trimmed callback and a later updated_at than %s", updated, profile.UpdatedAt)
	}
	invoiceA := flow.invoiceWithDefaultCallback(toko, "10000.00")
	if invoiceA.CallbackURL != "https://toko.example/webhook" {
		t.Errorf("2. invoice callback = %q, want the default", invoiceA.CallbackURL)
	}

	// 3. Callback diganti: invoice baru memakai yang baru, invoice A tetap yang lama.
	flow.setCallbackURL(toko, "https://toko.example/webhook-baru", "3. change callback")
	invoiceB := flow.invoiceWithDefaultCallback(toko, "5000.00")
	if invoiceB.CallbackURL != "https://toko.example/webhook-baru" {
		t.Errorf("3. new invoice callback = %q, want the new default", invoiceB.CallbackURL)
	}
	flow.expectInvoiceCallback(invoiceA.PaymentID, "https://toko.example/webhook")

	// 4. Saldo di profil mengikuti pembayaran.
	flow.expect(flow.pay(budi, invoiceA.PaymentID, "budi-1"), http.StatusCreated, "4. budi pays invoice A")
	if got := flow.profile(toko, "4. after payment").Balance; got != "10000.00" {
		t.Errorf("4. balance = %s, want 10000.00", got)
	}

	// 5. URL yang ditolak tidak mengubah callback yang tersimpan.
	for _, bad := range []string{"", "http://toko.example/webhook", "https://localhost/webhook", "/webhook"} {
		rec := flow.sendCallbackURL(toko.access, bad)
		flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", "5. callback "+bad)
	}
	if got := flow.profile(toko, "5. after rejections").CallbackURL; got == nil || *got != "https://toko.example/webhook-baru" {
		t.Errorf("5. callback = %v, want still https://toko.example/webhook-baru", got)
	}
}

func TestMerchantSettingsFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")

	// Hanya JWT merchant: API key tidak membuka dashboard, user biasa tidak punya profil merchant.
	for _, tt := range []struct {
		name, credential string
		status           int
		code             string
	}{
		{"api key", toko.apiKey, http.StatusUnauthorized, "UNAUTHORIZED"},
		{"user token", budi.access, http.StatusForbidden, "FORBIDDEN"},
	} {
		rec := flow.send(call{method: http.MethodGet, path: merchantProfilePath, accessToken: tt.credential})
		flow.expectRejected(rec, tt.status, tt.code, "profile with "+tt.name)
		rec = flow.sendCallbackURL(tt.credential, "https://toko.example/webhook")
		flow.expectRejected(rec, tt.status, tt.code, "callback with "+tt.name)
	}

	// Akun dinonaktifkan setelah token terbit: dicek lagi di database.
	flow.setActive(toko.userID, false)
	rec := flow.send(call{method: http.MethodGet, path: merchantProfilePath, accessToken: toko.access})
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "profile of a disabled account")
	rec = flow.sendCallbackURL(toko.access, "https://toko.example/webhook")
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "callback of a disabled account")
	flow.setActive(toko.userID, true)

	if got := flow.profile(toko, "after rejections").CallbackURL; got != nil {
		t.Errorf("callback = %q, want still null after all rejections", *got)
	}
}

// profile membaca GET /merchant/profile dan mewajibkan 200 + no-store.
func (f authFlow) profile(m flowMerchant, step string) flowMerchantProfile {
	f.t.Helper()
	rec := f.send(call{method: http.MethodGet, path: merchantProfilePath, accessToken: m.access})
	f.expect(rec, http.StatusOK, step)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Errorf("%s: Cache-Control = %q, want no-store", step, got)
	}
	return decode[flowMerchantProfile](f.t, rec)
}

// setCallbackURL mengganti callback default dan mewajibkan 200.
func (f authFlow) setCallbackURL(m flowMerchant, url, step string) flowMerchantProfile {
	f.t.Helper()
	rec := f.sendCallbackURL(m.access, url)
	f.expect(rec, http.StatusOK, step)
	return decode[flowMerchantProfile](f.t, rec)
}

func (f authFlow) sendCallbackURL(credential, url string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.send(call{method: http.MethodPatch, path: callbackURLPath, accessToken: credential,
		body: map[string]string{"callback_url": url}})
}

// invoiceWithDefaultCallback membuat invoice lewat Payment API tanpa callback_url.
func (f authFlow) invoiceWithDefaultCallback(m flowMerchant, amount string) flowPayment {
	f.t.Helper()
	rec := f.sendPayment(paymentAPIPath, m.apiKey, uuid.NewString(), `{"amount":"`+amount+`"}`)
	f.expect(rec, http.StatusCreated, "create invoice with the default callback")
	return decode[flowPayment](f.t, rec)
}

func (f authFlow) expectInvoiceCallback(paymentID, want string) {
	f.t.Helper()
	var got string
	if err := f.pool.QueryRow(f.t.Context(), "SELECT callback_url FROM payment_requests WHERE id = $1", paymentID).Scan(&got); err != nil {
		f.t.Fatalf("invoice callback: %v", err)
	}
	if got != want {
		f.t.Errorf("invoice %s callback = %q, want %q", paymentID, got, want)
	}
}

func parseFlowTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatalf("parse time %q: %v", value, err)
	}
	return parsed
}
