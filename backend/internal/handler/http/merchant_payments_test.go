package httphandler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/payment"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const merchantPaymentsPath = "/api/v1/merchant/payments"

func TestListMerchantPayments(t *testing.T) {
	paidAt := time.Date(2026, 11, 30, 3, 5, 0, 250000000, time.UTC)
	paid := paymentInvoice
	paid.Status = domain.PaymentRequestPaid
	paid.PaidAt = &paidAt
	pending := paymentInvoice
	pending.ID = uuid.MustParse("0196b3f2-7c1e-7d4a-9e1f-000000000002")
	pending.Description = nil
	service := &fakePaymentService{page: payment.MerchantPaymentPage{
		Payments: []domain.MerchantPaymentRequest{
			{Invoice: paid, LatestWebhook: &domain.WebhookSummary{
				EventType: domain.WebhookPaymentSucceeded, Status: domain.WebhookRetrying, AttemptCount: 2,
			}},
			{Invoice: pending},
		},
		NextCursor: "next-page",
	}}
	router, bearer := newPaymentRouter(t, service, "https://paywaysim.example", zap.NewNop())

	// merchant_id di query diabaikan: daftar selalu milik pemilik token.
	recorder := serveWithToken(router, http.MethodGet,
		merchantPaymentsPath+"?limit=2&cursor=abc&merchant_id="+uuid.NewString(), bearer)

	want := `{"data":[` +
		`{"payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","amount":"25000.50","currency":"IDR",` +
		`"description":"Kopi susu 2 gelas","callback_url":"https://toko.example/webhook","status":"paid",` +
		`"expires_at":"2026-11-30T03:15:00.5Z","paid_at":"2026-11-30T03:05:00.25Z","created_at":"2026-11-30T03:00:00.5Z",` +
		`"checkout_url":"https://paywaysim.example/pay/0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",` +
		`"latest_webhook":{"event_type":"payment.succeeded","status":"retrying","attempt_count":2}},` +
		`{"payment_id":"0196b3f2-7c1e-7d4a-9e1f-000000000002","amount":"25000.50","currency":"IDR",` +
		`"description":null,"callback_url":"https://toko.example/webhook","status":"pending",` +
		`"expires_at":"2026-11-30T03:15:00.5Z","paid_at":null,"created_at":"2026-11-30T03:00:00.5Z",` +
		`"checkout_url":"https://paywaysim.example/pay/0196b3f2-7c1e-7d4a-9e1f-000000000002","latest_webhook":null}` +
		`],"next_cursor":"next-page"}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// Query diteruskan mentah: usecase yang memeriksa limit dan cursor.
	wantInput := payment.ListForMerchantInput{MerchantUserID: paymentMerchantUserID, Limit: "2", Cursor: "abc"}
	if service.listWith == nil || *service.listWith != wantInput {
		t.Errorf("ListForMerchant input = %+v, want %+v", service.listWith, wantInput)
	}
}

// Halaman kosong tetap array, dan halaman terakhir mengirim next_cursor null. Tanpa PUBLIC_APP_URL,
// checkout_url null.
func TestListMerchantPayments_EmptyLastPage(t *testing.T) {
	router, bearer := newPaymentRouter(t, &fakePaymentService{}, "", zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, merchantPaymentsPath, bearer)

	if want := `{"data":[],"next_cursor":null}`; recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s, want 200 %s", recorder.Code, recorder.Body.String(), want)
	}
}

func TestListMerchantPayments_Errors(t *testing.T) {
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
		{"account gone", domain.ErrMerchantNotFound, http.StatusUnauthorized,
			`{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`},
		{"account disabled", domain.ErrUserInactive, http.StatusForbidden,
			`{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`},
		{"database down", errors.New("connection refused"), http.StatusInternalServerError,
			`{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.ErrorLevel)
			// Dibungkus seperti error asli, supaya pemetaan memakai errors.Is.
			service := &fakePaymentService{pageErr: fmt.Errorf("list: %w", tt.err)}
			router, bearer := newPaymentRouter(t, service, "", zap.New(core))

			recorder := serveWithToken(router, http.MethodGet, merchantPaymentsPath, bearer)

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			wantLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantLogs = 1
			}
			if got := logs.FilterMessage("list merchant payments failed").Len(); got != wantLogs {
				t.Errorf("error logs = %d, want %d", got, wantLogs)
			}
		})
	}
}

func TestListMerchantPayments_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakePaymentService{}
	router := gin.New()
	router.GET(merchantPaymentsPath, (&paymentHandler{payments: service}).listForMerchant)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, merchantPaymentsPath, nil))

	if recorder.Code != http.StatusInternalServerError || service.listWith != nil {
		t.Errorf("status = %d, listed %v; want 500 without calling the usecase", recorder.Code, service.listWith)
	}
}
