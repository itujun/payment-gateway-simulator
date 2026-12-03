package httphandler

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/admin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const adminWebhooksPath = "/api/v1/admin/webhooks"

func TestListAdminWebhooks(t *testing.T) {
	at := time.Date(2026, 12, 3, 3, 0, 0, 500000000, time.UTC)
	merchantID := uuid.MustParse("019a0000-0000-7000-8000-0000000000b1")
	paymentID := uuid.MustParse("019a0000-0000-7000-8000-0000000000c1")
	service := &fakeAdminService{webhooks: admin.WebhookPage{
		Webhooks: []domain.AdminWebhook{
			{
				ID: uuid.MustParse("019a0000-0000-7000-8000-000000000001"), MerchantID: merchantID, MerchantName: "TokoKopi",
				PaymentRequestID: paymentID, Type: domain.WebhookPaymentSucceeded, TargetURL: "https://toko.example/webhook",
				Status: domain.WebhookFailed, AttemptCount: 5, LastAttemptedAt: new(at.Add(time.Hour)),
				ResponseStatusCode: new(500), LastError: new("merchant answered HTTP 500"), CreatedAt: at,
			},
			{
				ID: uuid.MustParse("019a0000-0000-7000-8000-000000000002"), MerchantID: merchantID, MerchantName: "TokoKopi",
				PaymentRequestID: paymentID, Type: domain.WebhookRefundSucceeded, TargetURL: "https://toko.example/webhook",
				Status: domain.WebhookPending, NextRetryAt: new(at), CreatedAt: at,
			},
		},
		NextCursor: "next-page",
	}}
	router, bearer := newAdminRouter(t, service, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, adminWebhooksPath+"?status=failed&merchant_id=m&limit=2&cursor=abc", bearer)

	want := `{"data":[` +
		`{"id":"019a0000-0000-7000-8000-000000000001","merchant_id":"019a0000-0000-7000-8000-0000000000b1",` +
		`"merchant_name":"TokoKopi","payment_id":"019a0000-0000-7000-8000-0000000000c1","event_type":"payment.succeeded",` +
		`"target_url":"https://toko.example/webhook","status":"failed","attempt_count":5,"next_retry_at":null,` +
		`"last_attempted_at":"2026-12-03T04:00:00.5Z","response_status_code":500,` +
		`"last_error":"merchant answered HTTP 500","delivered_at":null,"created_at":"2026-12-03T03:00:00.5Z"},` +
		`{"id":"019a0000-0000-7000-8000-000000000002","merchant_id":"019a0000-0000-7000-8000-0000000000b1",` +
		`"merchant_name":"TokoKopi","payment_id":"019a0000-0000-7000-8000-0000000000c1","event_type":"refund.succeeded",` +
		`"target_url":"https://toko.example/webhook","status":"pending","attempt_count":0,` +
		`"next_retry_at":"2026-12-03T03:00:00.5Z","last_attempted_at":null,"response_status_code":null,` +
		`"last_error":null,"delivered_at":null,"created_at":"2026-12-03T03:00:00.5Z"}` +
		`],"next_cursor":"next-page"}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// Query diteruskan mentah: usecase yang memeriksa semuanya.
	wantInput := admin.ListWebhooksInput{AdminUserID: adminUserID, Status: "failed", MerchantID: "m", Limit: "2", Cursor: "abc"}
	if service.webhooksWith == nil || *service.webhooksWith != wantInput {
		t.Errorf("ListWebhooks input = %+v, want %+v", service.webhooksWith, wantInput)
	}
}

// Halaman kosong tetap array, dan halaman terakhir mengirim next_cursor null.
func TestListAdminWebhooks_EmptyLastPage(t *testing.T) {
	router, bearer := newAdminRouter(t, &fakeAdminService{}, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, adminWebhooksPath, bearer)

	if want := `{"data":[],"next_cursor":null}`; recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s, want 200 %s", recorder.Code, recorder.Body.String(), want)
	}
}

func TestListAdminWebhooks_Errors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"bad limit", domain.ErrInvalidPageLimit, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"limit harus bilangan bulat 1 sampai 100"}}`},
		{"bad cursor", domain.ErrInvalidCursor, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"cursor tidak valid, muat ulang dari halaman pertama"}}`},
		{"bad status", admin.ErrInvalidWebhookStatus, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"status harus pending, retrying, delivered, atau failed"}}`},
		// Pesan khusus daftar webhook: wallet_id tidak ada di route ini.
		{"bad merchant id", admin.ErrInvalidOwnerID, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"merchant_id harus UUID"}}`},
		{"admin gone", domain.ErrUserNotFound, http.StatusUnauthorized,
			`{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`},
		{"admin disabled", domain.ErrUserInactive, http.StatusForbidden,
			`{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`},
		{"database down", errors.New("connection refused"), http.StatusInternalServerError,
			`{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.ErrorLevel)
			// Dibungkus seperti error asli, supaya pemetaan memakai errors.Is.
			router, bearer := newAdminRouter(t, &fakeAdminService{err: fmt.Errorf("list: %w", tt.err)}, zap.New(core))

			recorder := serveWithToken(router, http.MethodGet, adminWebhooksPath, bearer)

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			// Hanya 500 yang dicatat sebagai error; kesalahan client bukan alarm.
			wantLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantLogs = 1
			}
			if got := logs.FilterMessage("list admin webhooks failed").Len(); got != wantLogs {
				t.Errorf("error logs = %d, want %d", got, wantLogs)
			}
		})
	}
}
