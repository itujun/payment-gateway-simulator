package httphandler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const midtransWebhookPath = "/api/v1/webhooks/midtrans"

// postMidtransNotification mengirim body seperti server Midtrans: tanpa Authorization.
func postMidtransNotification(router *gin.Engine, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, midtransWebhookPath, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestMidtransNotification(t *testing.T) {
	handled := wallet.NotificationResult{
		Topup:   domain.Topup{OrderID: "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f", Status: domain.TopupPending},
		Status:  domain.PaymentStatus{GatewayStatus: "expire"},
		Applied: true,
	}
	tests := []struct {
		name       string
		result     wallet.NotificationResult
		err        error
		wantStatus int
		wantBody   string
		wantLevel  zapcore.Level
		wantLog    string
	}{
		{"applied", handled, nil, http.StatusOK, "", zapcore.InfoLevel, "midtrans notification handled"},
		{"duplicate or still pending", wallet.NotificationResult{Topup: handled.Topup, Status: handled.Status}, nil,
			http.StatusOK, "", zapcore.InfoLevel, "midtrans notification handled"},
		// Mengulang tidak mengubah hasil: 200, tapi wajib terlihat sebagai error.
		{"anomaly", handled, fmt.Errorf("%w: order x amount differs", wallet.ErrPaymentAnomaly),
			http.StatusOK, "", zapcore.ErrorLevel, "midtrans notification not applied"},
		{"invalid body", wallet.NotificationResult{}, fmt.Errorf("midtrans: %w: missing signature_key", domain.ErrInvalidNotification),
			http.StatusBadRequest, `{"error":{"code":"INVALID_REQUEST","message":"Notifikasi tidak valid"}}`,
			zapcore.WarnLevel, "midtrans notification rejected: invalid body"},
		{"invalid signature", wallet.NotificationResult{}, domain.ErrInvalidNotificationSignature,
			http.StatusUnauthorized, `{"error":{"code":"INVALID_SIGNATURE","message":"Signature notifikasi tidak valid"}}`,
			zapcore.WarnLevel, "midtrans notification rejected: invalid signature"},
		{"unknown order", wallet.NotificationResult{}, domain.ErrTopupNotFound,
			http.StatusNotFound, `{"error":{"code":"TOPUP_NOT_FOUND","message":"Top-up tidak ditemukan"}}`,
			zapcore.WarnLevel, "midtrans notification for unknown order"},
		{"status API failed", wallet.NotificationResult{Topup: handled.Topup},
			errors.Join(domain.ErrPaymentGatewayUnavailable, errors.New("HTTP 401: Unauthorized")),
			http.StatusBadGateway, `{"error":{"code":"PAYMENT_GATEWAY_ERROR","message":"Status pembayaran belum bisa dipastikan"}}`,
			zapcore.ErrorLevel, "midtrans notification: payment status unavailable"},
		{"order unknown to Midtrans", wallet.NotificationResult{Topup: handled.Topup}, domain.ErrPaymentNotFound,
			http.StatusBadGateway, `{"error":{"code":"PAYMENT_GATEWAY_ERROR","message":"Status pembayaran belum bisa dipastikan"}}`,
			zapcore.ErrorLevel, "midtrans notification: payment status unavailable"},
		// Termasuk pembayaran sukses yang belum bisa dikredit (T1.15): 500 supaya Midtrans mengirim ulang.
		{"server error", handled, errors.New("wallet: crediting a paid top-up is not implemented yet"),
			http.StatusInternalServerError, `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			zapcore.ErrorLevel, "midtrans notification failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.InfoLevel)
			service := &fakeTopupService{notification: tt.result, notificationErr: tt.err}
			router := newGatewayTopupRouter(t, zap.New(core), newTestTokens(t), service)

			res := postMidtransNotification(router, `{"order_id":"abc"}`)

			if res.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", res.Code, tt.wantStatus)
			}
			if got := res.Body.String(); got != tt.wantBody {
				t.Errorf("body =\n%s\nwant\n%s", got, tt.wantBody)
			}
			if service.notificationBody != `{"order_id":"abc"}` {
				t.Errorf("service body = %q, want the raw request body", service.notificationBody)
			}
			entries := logs.FilterMessage(tt.wantLog).All()
			if len(entries) != 1 || entries[0].Level != tt.wantLevel {
				t.Fatalf("want one %s log %q, got %v", tt.wantLevel, tt.wantLog, logs.All())
			}
			// order_id dan status Midtrans ikut log bila sudah diketahui, supaya bisa ditelusuri.
			fields := entries[0].ContextMap()
			if tt.result.Topup.OrderID != "" && fields["order_id"] != tt.result.Topup.OrderID {
				t.Errorf("log order_id = %v, want %q", fields["order_id"], tt.result.Topup.OrderID)
			}
			if tt.result.Status.GatewayStatus != "" && fields["gateway_status"] != tt.result.Status.GatewayStatus {
				t.Errorf("log gateway_status = %v, want %q", fields["gateway_status"], tt.result.Status.GatewayStatus)
			}
		})
	}
}

// Log sukses mencatat apakah notifikasi ini yang mengubah top-up.
func TestMidtransNotification_LogsApplied(t *testing.T) {
	for _, applied := range []bool{true, false} {
		t.Run(fmt.Sprint(applied), func(t *testing.T) {
			core, logs := observer.New(zapcore.InfoLevel)
			service := &fakeTopupService{notification: wallet.NotificationResult{
				Topup:   domain.Topup{OrderID: "order-1", Status: domain.TopupPending},
				Applied: applied,
			}}
			router := newGatewayTopupRouter(t, zap.New(core), newTestTokens(t), service)

			postMidtransNotification(router, `{}`)

			entries := logs.FilterMessage("midtrans notification handled").All()
			if len(entries) != 1 {
				t.Fatalf("want one success log, got %v", logs.All())
			}
			fields := entries[0].ContextMap()
			if fields["applied"] != applied || fields["topup_status"] != "pending" {
				t.Errorf("log fields = %v, want applied=%v topup_status=pending", fields, applied)
			}
		})
	}
}

// Body yang melebihi BodyLimit ditolak sebelum usecase: tidak ada signature yang dihitung.
func TestMidtransNotification_BodyTooLarge(t *testing.T) {
	service := &fakeTopupService{}
	router := newGatewayTopupRouter(t, zap.NewNop(), newTestTokens(t), service)

	request := httptest.NewRequest(http.MethodPost, midtransWebhookPath, strings.NewReader(strings.Repeat("a", maxBodyBytes+1)))
	request.ContentLength = -1 // tanpa label ukuran: dibaca sampai MaxBytesReader memotongnya
	res := httptest.NewRecorder()
	router.ServeHTTP(res, request)

	if res.Code != http.StatusRequestEntityTooLarge || errorCode(t, res) != "PAYLOAD_TOO_LARGE" {
		t.Errorf("got %d %s, want 413 PAYLOAD_TOO_LARGE", res.Code, res.Body)
	}
	if service.notificationCalls != 0 {
		t.Errorf("service called %d times, want 0", service.notificationCalls)
	}
}

// Tanpa service (MIDTRANS_SERVER_KEY kosong), webhook tidak ada, sama dengan POST /wallet/topup.
func TestMidtransNotification_DisabledWithoutService(t *testing.T) {
	router := newGatewayTopupRouter(t, zap.NewNop(), newTestTokens(t), nil)

	res := postMidtransNotification(router, `{"order_id":"abc"}`)

	if res.Code != http.StatusNotFound || errorCode(t, res) != "NOT_FOUND" {
		t.Errorf("got %d %s, want 404 NOT_FOUND", res.Code, res.Body)
	}
}
