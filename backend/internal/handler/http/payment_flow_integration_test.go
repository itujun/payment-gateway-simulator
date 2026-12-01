//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Test di file ini menjalankan create payment request lewat kedua pintu (API key dan dashboard)
// sampai Redis (catatan idempotency) dan PostgreSQL (baris invoice) asli. Yang dibuktikan: kedua
// pintu berbagi catatan Idempotency-Key, setiap pintu hanya menerima kredensialnya sendiri, dan
// merchant hanya bisa membuat invoice untuk tokonya sendiri.

const (
	paymentAPIPath       = "/api/v1/payments"
	dashboardPaymentPath = "/api/v1/merchant/payments"
	// flowPublicAppURL sama dengan .env.example: checkout_url = origin ini + "/pay/" + id.
	flowPublicAppURL = "http://localhost:5173"
)

// flowPayment dibaca lewat struct lokal, bukan paymentRequestResponse, supaya nama field yang
// berubah ketahuan.
type flowPayment struct {
	PaymentID   string  `json:"payment_id"`
	MerchantID  string  `json:"merchant_id"`
	Amount      string  `json:"amount"`
	Currency    string  `json:"currency"`
	Description *string `json:"description"`
	CallbackURL string  `json:"callback_url"`
	Status      string  `json:"status"`
	ExpiresAt   string  `json:"expires_at"`
	CreatedAt   string  `json:"created_at"`
	CheckoutURL *string `json:"checkout_url"`
}

// flowMerchant adalah merchant yang sudah register dan login: API key untuk Payment API, access
// token untuk dashboard.
type flowMerchant struct {
	apiKey string
	access string
	userID string
}

func (f authFlow) merchant(email string) flowMerchant {
	f.t.Helper()
	apiKey := f.registerMerchant(email)
	session := f.login(email)
	return flowMerchant{apiKey: apiKey, access: session.access, userID: session.user.ID}
}

func TestCreatePaymentFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	const body = `{"amount":"25000.50","description":"  Kopi susu 2 gelas  ",` +
		`"callback_url":"https://toko.example/webhook","expires_in":900}`

	// 1. Server TokoKopi membuat invoice lewat Payment API.
	first := flow.sendPayment(paymentAPIPath, toko.apiKey, "order-1001", body)
	flow.expect(first, http.StatusCreated, "1. create via api key")
	if first.Header().Get("Idempotent-Replayed") != "" {
		t.Error("1. first create is marked as replayed")
	}
	invoice := decode[flowPayment](t, first)
	if invoice.Amount != "25000.50" || invoice.Currency != "IDR" || invoice.Status != "pending" ||
		invoice.CallbackURL != "https://toko.example/webhook" ||
		invoice.Description == nil || *invoice.Description != "Kopi susu 2 gelas" {
		t.Errorf("1. invoice = %+v, want 25000.50 IDR pending with the trimmed description", invoice)
	}
	if want := flowPublicAppURL + "/pay/" + invoice.PaymentID; invoice.CheckoutURL == nil || *invoice.CheckoutURL != want {
		t.Errorf("1. checkout_url = %v, want %s", invoice.CheckoutURL, want)
	}
	flow.expectLifetime(invoice, 15*time.Minute, "1.")
	if got := flow.merchantIDOf(toko); invoice.MerchantID != got {
		t.Errorf("1. merchant_id = %s, want TokoKopi's merchant %s", invoice.MerchantID, got)
	}
	flow.expectInvoiceCount(toko, 1, "1.")

	// 2. Retry dengan key dan body sama lewat dashboard: pintu lain, catatan yang sama, jadi
	//    response pertama diputar ulang tanpa invoice baru.
	retry := flow.sendPayment(dashboardPaymentPath, toko.access, "order-1001", body)
	flow.expect(retry, http.StatusCreated, "2. retry via dashboard")
	if retry.Header().Get("Idempotent-Replayed") != "true" {
		t.Error("2. retry through the other door is not replayed")
	}
	if retry.Body.String() != first.Body.String() {
		t.Errorf("2. replayed body differs:\n%s\nwant\n%s", retry.Body.String(), first.Body.String())
	}
	flow.expectInvoiceCount(toko, 1, "2.")

	// 3. Key sama untuk isi lain: ditolak, bukan invoice kedua.
	reused := flow.sendPayment(paymentAPIPath, toko.apiKey, "order-1001", `{"amount":"30000","callback_url":"https://toko.example/webhook"}`)
	flow.expectRejected(reused, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "3. same key, other amount")
	flow.expectInvoiceCount(toko, 1, "3.")

	// 4. Tanpa callback_url dan merchant belum punya default: 422, dan jawaban itu ikut disimpan.
	noCallback := flow.sendPayment(paymentAPIPath, toko.apiKey, "order-1002", `{"amount":"10000"}`)
	flow.expectRejected(noCallback, http.StatusUnprocessableEntity, "CALLBACK_URL_REQUIRED", "4. no callback")
	again := flow.sendPayment(paymentAPIPath, toko.apiKey, "order-1002", `{"amount":"10000"}`)
	if again.Code != http.StatusUnprocessableEntity || again.Header().Get("Idempotent-Replayed") != "true" {
		t.Errorf("4. retry = %d replayed %q, want the stored 422 replayed", again.Code, again.Header().Get("Idempotent-Replayed"))
	}
	flow.expectInvoiceCount(toko, 1, "4.")

	// 5. Dari dashboard tanpa expires_in dan deskripsi: berlaku 24 jam, deskripsi null.
	plain := flow.sendPayment(dashboardPaymentPath, toko.access, "order-1003", `{"amount":"10000","callback_url":"https://toko.example/webhook"}`)
	flow.expect(plain, http.StatusCreated, "5. create via dashboard")
	second := decode[flowPayment](t, plain)
	if second.Description != nil {
		t.Errorf("5. description = %q, want null", *second.Description)
	}
	flow.expectLifetime(second, 24*time.Hour, "5.")
	flow.expectInvoiceCount(toko, 2, "5.")

	// 6. Merchant lain dengan key yang sama: catatan Redis per akun, jadi invoice baru miliknya sendiri.
	lain := flow.merchant("lain@example.com")
	other := flow.sendPayment(paymentAPIPath, lain.apiKey, "order-1001", body)
	flow.expect(other, http.StatusCreated, "6. other merchant, same key")
	if other.Header().Get("Idempotent-Replayed") != "" {
		t.Error("6. other merchant got TokoKopi's replayed response")
	}
	if got := decode[flowPayment](t, other).MerchantID; got != flow.merchantIDOf(lain) {
		t.Errorf("6. merchant_id = %s, want the other merchant", got)
	}
	flow.expectInvoiceCount(toko, 2, "6.")
	flow.expectInvoiceCount(lain, 1, "6.")
}

func TestCreatePaymentFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	const body = `{"amount":"10000","callback_url":"https://toko.example/webhook"}`

	// Setiap pintu hanya menerima kredensialnya sendiri.
	t.Run("access token to payment api", func(t *testing.T) {
		rec := flow.sendPayment(paymentAPIPath, toko.access, "r-1", body)
		flow.expectRejected(rec, http.StatusUnauthorized, "UNAUTHORIZED", "jwt to payment api")
	})
	t.Run("api key to dashboard", func(t *testing.T) {
		rec := flow.sendPayment(dashboardPaymentPath, toko.apiKey, "r-2", body)
		flow.expectRejected(rec, http.StatusUnauthorized, "UNAUTHORIZED", "api key to dashboard")
	})
	t.Run("user account to dashboard", func(t *testing.T) {
		flow.register("budi@example.com")
		budi := flow.login("budi@example.com")
		rec := flow.sendPayment(dashboardPaymentPath, budi.access, "r-3", body)
		flow.expectRejected(rec, http.StatusForbidden, "FORBIDDEN", "user to dashboard")
	})
	t.Run("without idempotency key", func(t *testing.T) {
		rec := flow.sendPayment(paymentAPIPath, toko.apiKey, "", body)
		flow.expectRejected(rec, http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED", "no idempotency key")
	})
	t.Run("http callback in production", func(t *testing.T) {
		rec := flow.sendPayment(paymentAPIPath, toko.apiKey, "r-4", `{"amount":"10000","callback_url":"http://toko.example/webhook"}`)
		flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", "http callback")
	})
	// SSRF: newAuthFlow memakai aturan production, jadi alamat internal ditolak.
	t.Run("callback to cloud metadata", func(t *testing.T) {
		rec := flow.sendPayment(paymentAPIPath, toko.apiKey, "r-7", `{"amount":"10000","callback_url":"https://169.254.169.254/latest"}`)
		flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", "metadata callback")
	})
	// Akun nonaktif ditolak di kedua pintu: APIKeyAuth membaca is_active, dan jalur JWT dicek
	// usecase, karena access token masih berlaku sampai 15 menit.
	t.Run("disabled merchant", func(t *testing.T) {
		if _, err := flow.pool.Exec(t.Context(), "UPDATE users SET is_active = false WHERE id = $1", toko.userID); err != nil {
			t.Fatalf("disable merchant: %v", err)
		}
		rec := flow.sendPayment(paymentAPIPath, toko.apiKey, "r-5", body)
		flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "disabled merchant via api key")
		rec = flow.sendPayment(dashboardPaymentPath, toko.access, "r-6", body)
		flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "disabled merchant via dashboard")
	})

	flow.expectInvoiceCount(toko, 0, "after all rejections")
}

// sendPayment mengirim create payment request. idempotencyKey kosong berarti header tidak dikirim.
func (f authFlow) sendPayment(path, credential, idempotencyKey, body string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+credential)
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// expectLifetime memeriksa expires_at − created_at di response dan bahwa keduanya UTC.
func (f authFlow) expectLifetime(p flowPayment, want time.Duration, step string) {
	f.t.Helper()
	created, err1 := time.Parse(time.RFC3339Nano, p.CreatedAt)
	expires, err2 := time.Parse(time.RFC3339Nano, p.ExpiresAt)
	if err1 != nil || err2 != nil {
		f.t.Fatalf("%s parse times %q, %q: %v %v", step, p.CreatedAt, p.ExpiresAt, err1, err2)
	}
	if got := expires.Sub(created); got != want {
		f.t.Errorf("%s expires_at - created_at = %v, want %v", step, got, want)
	}
	if !strings.HasSuffix(p.CreatedAt, "Z") || !strings.HasSuffix(p.ExpiresAt, "Z") {
		f.t.Errorf("%s times %q, %q, want UTC (suffix Z)", step, p.CreatedAt, p.ExpiresAt)
	}
}

func (f authFlow) merchantIDOf(m flowMerchant) string {
	f.t.Helper()
	var id string
	if err := f.pool.QueryRow(f.t.Context(), "SELECT id::text FROM merchants WHERE user_id = $1", m.userID).Scan(&id); err != nil {
		f.t.Fatalf("merchant id: %v", err)
	}
	return id
}

func (f authFlow) expectInvoiceCount(m flowMerchant, want int, step string) {
	f.t.Helper()
	var got int
	err := f.pool.QueryRow(f.t.Context(), `
		SELECT count(*) FROM payment_requests
		WHERE merchant_id = (SELECT id FROM merchants WHERE user_id = $1)`, m.userID).Scan(&got)
	if err != nil {
		f.t.Fatalf("count invoices: %v", err)
	}
	if got != want {
		f.t.Errorf("%s invoices = %d, want %d", step, got, want)
	}
}
