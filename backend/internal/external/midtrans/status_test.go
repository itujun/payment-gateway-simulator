package midtrans

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// statusBody meniru response status API asli dari Sandbox (T1.14b): HTTP 200, semua nilai teks,
// gross_amount bersen ".00". merchant_id dan signature_key diganti nilai palsu.
func statusBody(statusCode, transactionStatus, fraudStatus string) string {
	return `{"status_code":"` + statusCode + `","transaction_id":"d0543203-a45e-4638-8e9c-930238a0e67e",` +
		`"gross_amount":"50000.00","currency":"IDR","order_id":"` + notifOrderID + `",` +
		`"payment_type":"bank_transfer","signature_key":"0000","transaction_status":"` + transactionStatus + `",` +
		`"fraud_status":"` + fraudStatus + `","status_message":"Success, transaction is found",` +
		`"merchant_id":"G000000000","va_numbers":[{"bank":"bca","va_number":"74440572120913038894320"}],` +
		`"payment_amounts":[],"transaction_time":"2026-11-29 00:50:15","expiry_time":"2026-11-30 00:50:15"}`
}

// Response asli Sandbox untuk order yang tidak dikenal: tetap HTTP 200.
const notFoundBody = `{"status_code":"404","status_message":"Transaction doesn't exist.","id":"23f0b581-0229-4f59-8570-a972bf4c1524"}`

func TestGetPaymentStatus_Request(t *testing.T) {
	// NotificationURL diisi supaya terlihat bahwa header override hanya untuk Snap.
	client, got, _ := newTestClient(t, Config{NotificationURL: "https://example.ngrok-free.dev/api/v1/webhooks/midtrans"},
		reply(http.StatusOK, statusBody("201", "pending", "accept")))

	if _, err := client.GetPaymentStatus(t.Context(), notifOrderID); err != nil {
		t.Fatalf("GetPaymentStatus: %v", err)
	}
	if want := "/v2/" + notifOrderID + "/status"; got.method != http.MethodGet || got.path != want {
		t.Errorf("request = %s %s, want GET %s", got.method, got.path, want)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testServerKey+":"))
	if v := got.header.Get("Authorization"); v != wantAuth {
		t.Errorf("Authorization = %q, want %q", v, wantAuth)
	}
	if v := got.header.Get("Accept"); v != "application/json" {
		t.Errorf("Accept = %q, want application/json", v)
	}
	for _, name := range []string{"X-Override-Notification", "Content-Type"} {
		if v := got.header.Get(name); v != "" {
			t.Errorf("header %s = %q, want none on a status request", name, v)
		}
	}
	if got.body != "" {
		t.Errorf("body = %q, want empty", got.body)
	}
}

// Order ID masuk ke path, jadi karakter seperti "/" wajib di-escape supaya tidak menjadi
// segmen path lain.
func TestGetPaymentStatus_EscapesOrderID(t *testing.T) {
	client, got, _ := newTestClient(t, Config{}, reply(http.StatusOK, notFoundBody))

	_, _ = client.GetPaymentStatus(t.Context(), "a/b?c")
	if want := "/v2/a%2Fb%3Fc/status"; got.path != want {
		t.Errorf("path = %q, want %q", got.path, want)
	}
}

func TestGetPaymentStatus_Outcomes(t *testing.T) {
	tests := []struct {
		name              string
		statusCode        string
		transactionStatus string
		fraudStatus       string
		want              domain.PaymentOutcome
	}{
		{"settlement", "200", "settlement", "accept", domain.PaymentPaid},
		{"card capture accepted", "200", "capture", "accept", domain.PaymentPaid},
		{"card capture challenged", "200", "capture", "challenge", domain.PaymentPending},
		{"pending", "201", "pending", "accept", domain.PaymentPending},
		{"deny", "202", "deny", "deny", domain.PaymentFailed},
		// cancel memakai status_code "200", sama dengan settlement (terbukti di Sandbox).
		{"cancel", "200", "cancel", "accept", domain.PaymentFailed},
		{"failure", "202", "failure", "", domain.PaymentFailed},
		{"expire", "407", "expire", "accept", domain.PaymentExpired},
		{"refund", "200", "refund", "accept", domain.PaymentUnhandled},
		{"partial refund", "200", "partial_refund", "accept", domain.PaymentUnhandled},
		{"chargeback", "200", "chargeback", "accept", domain.PaymentUnhandled},
		{"card authorize", "200", "authorize", "accept", domain.PaymentUnhandled},
		{"unknown status", "200", "something_new", "accept", domain.PaymentUnhandled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _, _ := newTestClient(t, Config{}, reply(http.StatusOK, statusBody(tt.statusCode, tt.transactionStatus, tt.fraudStatus)))

			got, err := client.GetPaymentStatus(t.Context(), notifOrderID)
			if err != nil {
				t.Fatalf("GetPaymentStatus: %v", err)
			}
			want := domain.PaymentStatus{
				OrderID:       notifOrderID,
				Amount:        5_000_000, // "50000.00" = Rp50.000,00
				Outcome:       tt.want,
				GatewayStatus: tt.transactionStatus,
			}
			if got != want {
				t.Errorf("status = %+v, want %+v", got, want)
			}
		})
	}
}

// Order yang tidak dikenal bukan gateway yang rusak: pemanggil perlu membedakannya.
func TestGetPaymentStatus_NotFound(t *testing.T) {
	client, _, _ := newTestClient(t, Config{}, reply(http.StatusOK, notFoundBody))

	_, err := client.GetPaymentStatus(t.Context(), notifOrderID)
	if !errors.Is(err, domain.ErrPaymentNotFound) {
		t.Fatalf("err = %v, want %v", err, domain.ErrPaymentNotFound)
	}
	if errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
		t.Errorf("err = %v; an unknown order is not a gateway failure", err)
	}
}

func TestGetPaymentStatus_GatewayFailures(t *testing.T) {
	valid := statusBody("200", "settlement", "accept")
	tests := []struct {
		name       string
		status     int
		body       string
		wantDetail string
	}{
		// Response asli Sandbox untuk key yang salah.
		{"wrong server key", http.StatusUnauthorized, `{"error":"Unauthorized"}`, "HTTP 401: Unauthorized"},
		{"server error", http.StatusInternalServerError, "<html>oops</html>", "HTTP 500: Internal Server Error"},
		{"not JSON", http.StatusOK, "not json", "not valid JSON"},
		{"error in body", http.StatusOK, `{"status_code":"500","status_message":"Sorry. Our system is recovering from unexpected issues. Please retry."}`,
			`status_code "500": Sorry. Our system is recovering`},
		{"answer for another order", http.StatusOK, strings.Replace(valid, notifOrderID, "other-order", 1), `response for order "other-order"`},
		{"amount with comma", http.StatusOK, strings.Replace(valid, `"50000.00"`, `"50.000,00"`, 1), `invalid gross_amount "50.000,00"`},
		{"amount missing", http.StatusOK, strings.Replace(valid, `"gross_amount":"50000.00",`, "", 1), `invalid gross_amount ""`},
		{"amount as number", http.StatusOK, strings.Replace(valid, `"50000.00"`, `50000.00`, 1), "not valid JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _, _ := newTestClient(t, Config{}, reply(tt.status, tt.body))

			got, err := client.GetPaymentStatus(t.Context(), notifOrderID)
			if !errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
				t.Fatalf("err = %v, want %v", err, domain.ErrPaymentGatewayUnavailable)
			}
			if !strings.Contains(err.Error(), tt.wantDetail) {
				t.Errorf("err = %q, want detail %q", err, tt.wantDetail)
			}
			if strings.Contains(err.Error(), testServerKey) {
				t.Errorf("error leaks the server key: %v", err)
			}
			if got != (domain.PaymentStatus{}) {
				t.Errorf("status = %+v, want zero value", got)
			}
		})
	}
}

// Sama dengan Snap: Midtrans yang lambat adalah kegagalan gateway (webhook menjawab non-2xx dan
// Midtrans mengirim ulang), bukan ctx pemanggil yang habis.
func TestGetPaymentStatus_Timeout(t *testing.T) {
	client, _, _ := newTestClient(t, Config{Timeout: 50 * time.Millisecond}, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})

	start := time.Now()
	_, err := client.GetPaymentStatus(t.Context(), notifOrderID)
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

func TestGetPaymentStatus_CallerCanceled(t *testing.T) {
	client, _, _ := newTestClient(t, Config{}, reply(http.StatusOK, statusBody("200", "settlement", "accept")))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := client.GetPaymentStatus(ctx, notifOrderID)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want %v", err, context.Canceled)
	}
	if errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
		t.Errorf("err = %v; a canceled caller is not a gateway failure", err)
	}
}

func TestGetPaymentStatus_Unreachable(t *testing.T) {
	client, _, _ := newTestClient(t, Config{}, reply(http.StatusOK, notFoundBody))
	client.apiURL = "http://127.0.0.1:1" // port 1: koneksi ditolak

	if _, err := client.GetPaymentStatus(t.Context(), notifOrderID); !errors.Is(err, domain.ErrPaymentGatewayUnavailable) {
		t.Errorf("err = %v, want %v", err, domain.ErrPaymentGatewayUnavailable)
	}
}

// Order ID kosong adalah bug pemanggil: ditolak tanpa memanggil Midtrans dan bukan gateway error.
func TestGetPaymentStatus_EmptyOrderID(t *testing.T) {
	client, _, calls := newTestClient(t, Config{}, reply(http.StatusOK, notFoundBody))

	_, err := client.GetPaymentStatus(t.Context(), "")
	if err == nil || errors.Is(err, domain.ErrPaymentGatewayUnavailable) || errors.Is(err, domain.ErrPaymentNotFound) {
		t.Errorf("err = %v, want a plain caller error", err)
	}
	if *calls != 0 {
		t.Errorf("Midtrans called %d times, want 0", *calls)
	}
}
