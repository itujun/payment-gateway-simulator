package midtrans

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Bentuk key sandbox Midtrans, bukan key asli.
const testServerKey = "SB-Mid-server-TestOnlyNotARealKey123"

// Contoh response 201 Snap (bentuknya sama dengan response asli di T1.12).
const createdBody = `{"token":"66e4fa55-fdac-4ef9-91b5-733b97d1b862",` +
	`"redirect_url":"https://app.sandbox.midtrans.com/snap/v4/redirection/66e4fa55-fdac-4ef9-91b5-733b97d1b862"}`

var wib = time.FixedZone("WIB", 7*60*60)

func validRequest() domain.PaymentSessionRequest {
	return domain.PaymentSessionRequest{
		OrderID: "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",
		Amount:  5_000_000, // Rp50.000,00
		// Pecahan detik dibuang oleh format Snap; zona waktu ikut sebagai offset.
		StartTime: time.Date(2026, 11, 28, 17, 15, 30, 999_000_000, wib),
		Expiry:    60 * time.Minute,
	}
}

// capturedRequest adalah request yang diterima server palsu.
type capturedRequest struct {
	method, path, body string
	header             http.Header
}

// newTestClient menyalakan server palsu yang menjawab lewat respond, lalu membuat Client yang
// mengarah ke sana. calls menghitung request yang sampai ke server.
func newTestClient(t *testing.T, cfg Config, respond func(w http.ResponseWriter, r *http.Request)) (*Client, *capturedRequest, *int) {
	t.Helper()
	var got capturedRequest
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		// EscapedPath: path persis seperti dikirim, supaya escape order ID terlihat.
		got = capturedRequest{method: r.Method, path: r.URL.EscapedPath(), body: string(body), header: r.Header.Clone()}
		respond(w, r)
	}))
	t.Cleanup(server.Close)

	if cfg.ServerKey == "" {
		cfg.ServerKey = testServerKey
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 2 * time.Second
	}
	client := New(cfg)
	client.snapURL = server.URL + "/snap/v1/transactions"
	client.apiURL = server.URL
	return client, &got, &calls
}

func reply(status int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestNew_URLs(t *testing.T) {
	if got := New(Config{}).snapURL; got != sandboxSnapURL {
		t.Errorf("default snapURL = %q, want sandbox %q", got, sandboxSnapURL)
	}
	if got := New(Config{Production: true}).snapURL; got != productionSnapURL {
		t.Errorf("production snapURL = %q, want %q", got, productionSnapURL)
	}
	if got := New(Config{}).apiURL; got != sandboxAPIURL {
		t.Errorf("default apiURL = %q, want sandbox %q", got, sandboxAPIURL)
	}
	if got := New(Config{Production: true}).apiURL; got != productionAPIURL {
		t.Errorf("production apiURL = %q, want %q", got, productionAPIURL)
	}
}

func TestCreatePaymentSession(t *testing.T) {
	client, got, _ := newTestClient(t, Config{
		NotificationURL: "https://example.ngrok-free.dev/api/v1/webhooks/midtrans",
		FinishURL:       "http://localhost:5173/user/topups/finish",
	}, reply(http.StatusCreated, createdBody))

	session, err := client.CreatePaymentSession(t.Context(), validRequest())
	if err != nil {
		t.Fatalf("CreatePaymentSession: %v", err)
	}
	want := domain.PaymentSession{
		Token:       "66e4fa55-fdac-4ef9-91b5-733b97d1b862",
		RedirectURL: "https://app.sandbox.midtrans.com/snap/v4/redirection/66e4fa55-fdac-4ef9-91b5-733b97d1b862",
	}
	if session != want {
		t.Errorf("session = %+v, want %+v", session, want)
	}

	if got.method != http.MethodPost || got.path != "/snap/v1/transactions" {
		t.Errorf("request = %s %s, want POST /snap/v1/transactions", got.method, got.path)
	}
	// Basic Auth Midtrans: server key sebagai username, password kosong.
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testServerKey+":"))
	for name, value := range map[string]string{
		"Authorization":           wantAuth,
		"Content-Type":            "application/json",
		"Accept":                  "application/json",
		"X-Override-Notification": "https://example.ngrok-free.dev/api/v1/webhooks/midtrans",
	} {
		if v := got.header.Get(name); v != value {
			t.Errorf("header %s = %q, want %q", name, v, value)
		}
	}
	// Ditulis literal supaya salah nama field, satuan, atau format waktu langsung terlihat.
	wantBody := `{"transaction_details":{"order_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","gross_amount":50000},` +
		`"expiry":{"start_time":"2026-11-28 17:15:30 +0700","unit":"minute","duration":60},` +
		`"enabled_payments":["bca_va","bni_va","bri_va","gopay","shopeepay","other_qris"],` +
		`"callbacks":{"finish":"http://localhost:5173/user/topups/finish"}}`
	if got.body != wantBody {
		t.Errorf("body =\n%s\nwant\n%s", got.body, wantBody)
	}
}

// Tanpa NotificationURL dan FinishURL, Midtrans memakai setelan dashboard: header dan callbacks
// tidak dikirim sama sekali (bukan dikirim kosong).
func TestCreatePaymentSession_WithoutOptionalURLs(t *testing.T) {
	client, got, _ := newTestClient(t, Config{}, reply(http.StatusCreated, createdBody))

	if _, err := client.CreatePaymentSession(t.Context(), validRequest()); err != nil {
		t.Fatalf("CreatePaymentSession: %v", err)
	}
	if _, ok := got.header["X-Override-Notification"]; ok {
		t.Errorf("X-Override-Notification sent: %q", got.header.Get("X-Override-Notification"))
	}
	if strings.Contains(got.body, "callbacks") {
		t.Errorf("body contains callbacks: %s", got.body)
	}
}

// Semua kegagalan dari sisi Midtrans menjadi ErrPaymentGatewayUnavailable dengan detail yang bisa
// dibaca di log, tanpa server key.
func TestCreatePaymentSession_GatewayFailures(t *testing.T) {
	tests := []struct {
		name       string
		respond    func(http.ResponseWriter, *http.Request)
		wantDetail string
	}{
		{
			name:       "rejected with error messages",
			respond:    reply(http.StatusUnauthorized, `{"error_messages":["Access denied due to unauthorized transaction, please check client or server key"]}`),
			wantDetail: "HTTP 401: Access denied due to unauthorized transaction",
		},
		{
			name:       "several error messages",
			respond:    reply(http.StatusBadRequest, `{"error_messages":["first problem","second problem"]}`),
			wantDetail: "HTTP 400: first problem; second problem",
		},
		{
			name:       "server error without JSON",
			respond:    reply(http.StatusBadGateway, "<html>bad gateway</html>"),
			wantDetail: "HTTP 502: Bad Gateway",
		},
		{
			name:       "created but not JSON",
			respond:    reply(http.StatusCreated, "not json"),
			wantDetail: "not valid JSON",
		},
		{
			name:       "created without token",
			respond:    reply(http.StatusCreated, `{"redirect_url":"https://app.sandbox.midtrans.com/x"}`),
			wantDetail: "without token or redirect_url",
		},
		{
			name:       "created without redirect url",
			respond:    reply(http.StatusCreated, `{"token":"abc"}`),
			wantDetail: "without token or redirect_url",
		},
		{
			// 200 bukan sukses Snap: transaksi baru selalu 201.
			name:       "ok instead of created",
			respond:    reply(http.StatusOK, createdBody),
			wantDetail: "HTTP 200",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _, _ := newTestClient(t, Config{}, tt.respond)

			session, err := client.CreatePaymentSession(t.Context(), validRequest())
			if !errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
				t.Fatalf("err = %v, want %v", err, domain.ErrPaymentGatewayUnavailable)
			}
			if !strings.Contains(err.Error(), tt.wantDetail) {
				t.Errorf("err = %q, want detail %q", err, tt.wantDetail)
			}
			if strings.Contains(err.Error(), testServerKey) {
				t.Errorf("error leaks the server key: %v", err)
			}
			if session != (domain.PaymentSession{}) {
				t.Errorf("session = %+v, want zero value", session)
			}
		})
	}
}

// Midtrans yang lebih lambat dari Timeout adalah kegagalan gateway, bukan ctx pemanggil yang
// habis: handler harus menjawab 502, bukan menganggap client sudah pergi.
func TestCreatePaymentSession_Timeout(t *testing.T) {
	client, _, _ := newTestClient(t, Config{Timeout: 50 * time.Millisecond}, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})

	start := time.Now()
	_, err := client.CreatePaymentSession(t.Context(), validRequest())
	if !errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
		t.Fatalf("err = %v, want %v", err, domain.ErrPaymentGatewayUnavailable)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v; a Midtrans timeout must not look like the caller's deadline", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("call took %v, want it cut off near the 50ms timeout", elapsed)
	}
}

// ctx pemanggil yang batal (client menutup koneksi) bukan kesalahan Midtrans.
func TestCreatePaymentSession_CallerCanceled(t *testing.T) {
	client, _, _ := newTestClient(t, Config{}, reply(http.StatusCreated, createdBody))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := client.CreatePaymentSession(ctx, validRequest())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want %v", err, context.Canceled)
	}
	if errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
		t.Errorf("err = %v; a canceled caller is not a gateway failure", err)
	}
}

func TestCreatePaymentSession_Unreachable(t *testing.T) {
	client, _, _ := newTestClient(t, Config{}, reply(http.StatusCreated, createdBody))
	client.snapURL = "http://127.0.0.1:1/snap/v1/transactions" // port 1: koneksi ditolak

	if _, err := client.CreatePaymentSession(t.Context(), validRequest()); !errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
		t.Errorf("err = %v, want %v", err, domain.ErrPaymentGatewayUnavailable)
	}
}

// Permintaan yang tidak bisa dikirim apa adanya adalah bug pemanggil: ditolak tanpa memanggil
// Midtrans, dan tidak disamarkan sebagai gateway yang gagal.
func TestCreatePaymentSession_InvalidRequest(t *testing.T) {
	tests := []struct {
		name string
		edit func(*domain.PaymentSessionRequest)
	}{
		{name: "empty order id", edit: func(r *domain.PaymentSessionRequest) { r.OrderID = "" }},
		{name: "cents", edit: func(r *domain.PaymentSessionRequest) { r.Amount = 5_000_050 }},
		{name: "zero amount", edit: func(r *domain.PaymentSessionRequest) { r.Amount = 0 }},
		{name: "no expiry", edit: func(r *domain.PaymentSessionRequest) { r.Expiry = 0 }},
		{name: "expiry not whole minutes", edit: func(r *domain.PaymentSessionRequest) { r.Expiry = 90 * time.Second }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _, calls := newTestClient(t, Config{}, reply(http.StatusCreated, createdBody))
			req := validRequest()
			tt.edit(&req)

			_, err := client.CreatePaymentSession(t.Context(), req)
			if err == nil || errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
				t.Errorf("err = %v, want a request error that is not a gateway failure", err)
			}
			if *calls != 0 {
				t.Errorf("Midtrans was called %d times, want 0", *calls)
			}
		})
	}
}

// Client mengimplementasikan port domain.
var _ domain.PaymentGateway = (*Client)(nil)
