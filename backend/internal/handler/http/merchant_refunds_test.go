package httphandler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/refund"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const merchantRefundsPath = "/api/v1/merchant/refunds"

func TestListMerchantRefunds(t *testing.T) {
	failed := refundResult
	failed.ID = uuid.MustParse("0196b3f2-0000-7000-8000-00000000dddd")
	failed.Status = domain.RefundFailed
	failed.FailureCode = new(domain.RefundInsufficientMerchantBalance)
	failed.Reason = nil
	service := &fakeRefundService{page: refund.MerchantRefundPage{
		Refunds: []domain.MerchantRefund{
			{Refund: refundResult, PaymentDescription: new("Kopi susu 2 gelas")},
			{Refund: failed},
		},
		NextCursor: "next-page",
	}}
	router, bearer := newRefundRouter(t, service, zap.NewNop())

	// merchant_id di query diabaikan: riwayat selalu milik pemilik token.
	recorder := serveWithToken(router, http.MethodGet,
		merchantRefundsPath+"?limit=2&cursor=abc&merchant_id="+uuid.NewString(), bearer)

	want := `{"data":[` +
		`{"refund_id":"0196b3f2-0000-7000-8000-00000000cccc","payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",` +
		`"merchant_id":"` + paymentInvoice.MerchantID.String() + `","amount":"25000.50","currency":"IDR",` +
		`"status":"succeeded","failure_code":null,"reason":"Barang rusak",` +
		`"reference_id":"5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c","processed_at":"2026-11-30T04:00:00.75Z",` +
		`"payment_description":"Kopi susu 2 gelas"},` +
		`{"refund_id":"0196b3f2-0000-7000-8000-00000000dddd","payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",` +
		`"merchant_id":"` + paymentInvoice.MerchantID.String() + `","amount":"25000.50","currency":"IDR",` +
		`"status":"failed","failure_code":"insufficient_merchant_balance","reason":null,` +
		`"reference_id":"5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c","processed_at":"2026-11-30T04:00:00.75Z",` +
		`"payment_description":null}` +
		`],"next_cursor":"next-page"}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// Query diteruskan mentah: usecase yang memeriksa limit dan cursor.
	wantInput := refund.ListForMerchantInput{MerchantUserID: paymentMerchantUserID, Limit: "2", Cursor: "abc"}
	if service.listWith == nil || *service.listWith != wantInput {
		t.Errorf("ListForMerchant input = %+v, want %+v", service.listWith, wantInput)
	}
	if service.got != nil {
		t.Errorf("Create called with %+v, want a read-only list", service.got)
	}
}

// Halaman kosong tetap array, dan halaman terakhir mengirim next_cursor null.
func TestListMerchantRefunds_EmptyLastPage(t *testing.T) {
	router, bearer := newRefundRouter(t, &fakeRefundService{}, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, merchantRefundsPath, bearer)

	if want := `{"data":[],"next_cursor":null}`; recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s, want 200 %s", recorder.Code, recorder.Body.String(), want)
	}
}

func TestListMerchantRefunds_Errors(t *testing.T) {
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
			service := &fakeRefundService{pageErr: fmt.Errorf("list: %w", tt.err)}
			router, bearer := newRefundRouter(t, service, zap.New(core))

			recorder := serveWithToken(router, http.MethodGet, merchantRefundsPath, bearer)

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			wantLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantLogs = 1
			}
			if got := logs.FilterMessage("list merchant refunds failed").Len(); got != wantLogs {
				t.Errorf("error logs = %d, want %d", got, wantLogs)
			}
		})
	}
}

func TestListMerchantRefunds_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeRefundService{}
	router := gin.New()
	router.GET(merchantRefundsPath, (&refundHandler{refunds: service}).listForMerchant)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, merchantRefundsPath, nil))

	if recorder.Code != http.StatusInternalServerError || service.listWith != nil {
		t.Errorf("status = %d, listed %v; want 500 without calling the usecase", recorder.Code, service.listWith)
	}
}
