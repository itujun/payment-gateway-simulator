package httphandler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/refund"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeRefundService mencatat input dan mengembalikan hasil yang disiapkan test; got dan listWith
// nil berarti usecase tidak dipanggil.
type fakeRefundService struct {
	refund domain.Refund
	err    error
	got    *refund.CreateInput

	page     refund.MerchantRefundPage
	pageErr  error
	listWith *refund.ListForMerchantInput
}

func (f *fakeRefundService) Create(_ context.Context, in refund.CreateInput) (domain.Refund, error) {
	f.got = &in
	return f.refund, f.err
}

func (f *fakeRefundService) ListForMerchant(_ context.Context, in refund.ListForMerchantInput) (refund.MerchantRefundPage, error) {
	f.listWith = &in
	return f.page, f.pageErr
}

// refundResult adalah refund succeeded atas paymentInvoice, dengan alasan.
var refundResult = domain.Refund{
	ID:               uuid.MustParse("0196b3f2-0000-7000-8000-00000000cccc"),
	PaymentRequestID: paymentInvoice.ID,
	MerchantID:       paymentInvoice.MerchantID,
	Amount:           paymentInvoice.Amount,
	Status:           domain.RefundSucceeded,
	Reason:           new("Barang rusak"),
	ReferenceID:      uuid.MustParse("5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c"),
	CreatedAt:        time.Date(2026, 11, 30, 4, 0, 0, 750000000, time.UTC),
}

func newRefundRouter(t *testing.T, service *fakeRefundService, log *zap.Logger) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	router, err := NewRouter(log, Dependencies{
		RateLimiter:  allowAll{},
		Idempotency:  alwaysStart{},
		Refund:       service,
		AccessTokens: tokens,
		APIKeys:      paymentAPIKeys{},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, newBearerFor(t, tokens, paymentMerchantUserID, domain.RoleMerchant)
}

// refundDoors adalah dua pintu refund untuk invoice paymentID beserta kredensialnya.
func refundDoors(dashboardBearer, paymentID string) map[string]string {
	return map[string]string{
		"/api/v1/payments/" + paymentID + "/refund":          "Bearer " + testAPIKey,
		"/api/v1/merchant/payments/" + paymentID + "/refund": dashboardBearer,
	}
}

// postRefund mengirim refund dengan Idempotency-Key "refund-1"; body kosong berarti tanpa body.
func postRefund(router *gin.Engine, path, authorization, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(http.MethodPost, path, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Idempotency-Key", "refund-1")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestCreateRefund(t *testing.T) {
	code := domain.RefundInsufficientMerchantBalance
	failed := refundResult
	failed.Status = domain.RefundFailed
	failed.FailureCode = &code
	failed.Reason = nil

	tests := []struct {
		name   string
		refund domain.Refund
		want   string
	}{
		{"succeeded", refundResult, `{"refund_id":"0196b3f2-0000-7000-8000-00000000cccc",` +
			`"payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","merchant_id":"0196b3f2-0000-7000-8000-00000000aaaa",` +
			`"amount":"25000.50","currency":"IDR","status":"succeeded","failure_code":null,"reason":"Barang rusak",` +
			`"reference_id":"5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c","processed_at":"2026-11-30T04:00:00.75Z"}`},
		// Refund failed tetap 201: refund-nya tercatat, hanya uangnya yang tidak berpindah.
		{"failed", failed, `{"refund_id":"0196b3f2-0000-7000-8000-00000000cccc",` +
			`"payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","merchant_id":"0196b3f2-0000-7000-8000-00000000aaaa",` +
			`"amount":"25000.50","currency":"IDR","status":"failed","failure_code":"insufficient_merchant_balance",` +
			`"reason":null,"reference_id":"5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c","processed_at":"2026-11-30T04:00:00.75Z"}`},
	}
	// Nama endpoint ditulis sebagai teks, bukan konstanta router, supaya salah ketik ketahuan. Kedua
	// pintu menghasilkan reference yang sama: catatan idempotency dipakai bersama.
	wantReference := idempotency.Key{Subject: paymentMerchantUserID.String(), Endpoint: "refund-create", Value: "refund-1"}.ReferenceID()
	for _, tt := range tests {
		service := &fakeRefundService{refund: tt.refund}
		router, bearer := newRefundRouter(t, service, zap.NewNop())
		for path, authorization := range refundDoors(bearer, paymentInvoice.ID.String()) {
			t.Run(tt.name+" "+path, func(t *testing.T) {
				service.got = nil
				// merchant_id di body harus diabaikan: merchant selalu pemilik kredensial.
				recorder := postRefund(router, path, authorization,
					`{"reason":"  Barang rusak ","merchant_id":"`+uuid.NewString()+`"}`)

				if recorder.Code != http.StatusCreated {
					t.Fatalf("status = %d, want 201; body %s", recorder.Code, recorder.Body.String())
				}
				if got := recorder.Body.String(); got != tt.want {
					t.Errorf("body = %s\nwant %s", got, tt.want)
				}
				if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
					t.Errorf("Cache-Control = %q, want no-store", got)
				}
				// Alasan diteruskan mentah: usecase yang merapikannya.
				wantInput := refund.CreateInput{
					MerchantUserID: paymentMerchantUserID,
					PaymentID:      paymentInvoice.ID,
					Reason:         "  Barang rusak ",
					ReferenceID:    wantReference,
				}
				if service.got == nil || *service.got != wantInput {
					t.Errorf("Create input = %+v, want %+v", service.got, wantInput)
				}
			})
		}
	}
}

// Alasan opsional: tanpa body, body kosong, dan objek kosong semuanya refund tanpa alasan.
func TestCreateRefund_OptionalBody(t *testing.T) {
	for _, body := range []string{"", " \n", "{}", `{"reason":""}`, "null"} {
		t.Run(fmt.Sprintf("%q", body), func(t *testing.T) {
			service := &fakeRefundService{refund: refundResult}
			router, bearer := newRefundRouter(t, service, zap.NewNop())

			recorder := postRefund(router, "/api/v1/merchant/payments/"+paymentInvoice.ID.String()+"/refund", bearer, body)

			if recorder.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201; body %s", recorder.Code, recorder.Body.String())
			}
			if service.got == nil || service.got.Reason != "" {
				t.Errorf("Create input = %+v, want an empty reason", service.got)
			}
		})
	}
}

// Body yang tidak bisa dibaca dan ID yang bukan UUID ditolak sebelum usecase dipanggil.
func TestCreateRefund_InvalidRequest(t *testing.T) {
	invalidJSON := `{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`
	tests := []struct {
		name      string
		paymentID string
		body      string
		wantCode  int
		wantBody  string
	}{
		{"truncated JSON", paymentInvoice.ID.String(), `{"reason":"rusak"`, http.StatusBadRequest, invalidJSON},
		{"reason not a string", paymentInvoice.ID.String(), `{"reason":5}`, http.StatusBadRequest, invalidJSON},
		{"not an object", paymentInvoice.ID.String(), `["rusak"]`, http.StatusBadRequest, invalidJSON},
		{"id not a UUID", "abc", "", http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"ID payment request harus UUID"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeRefundService{}
			router, bearer := newRefundRouter(t, service, zap.NewNop())

			recorder := postRefund(router, "/api/v1/merchant/payments/"+tt.paymentID+"/refund", bearer, tt.body)

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			if service.got != nil {
				t.Errorf("Create called with %+v, want no call", service.got)
			}
		})
	}
}

func TestCreateRefund_Errors(t *testing.T) {
	disabled := `{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"reason too long", refund.ErrInvalidReason, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"Alasan refund maksimal 255 karakter"}}`},
		{"not found", domain.ErrPaymentRequestNotFound, http.StatusNotFound,
			`{"error":{"code":"PAYMENT_NOT_FOUND","message":"Payment request tidak ditemukan"}}`},
		{"already refunded", domain.ErrPaymentRequestAlreadyRefunded, http.StatusConflict,
			`{"error":{"code":"PAYMENT_ALREADY_REFUNDED","message":"Payment request sudah di-refund"}}`},
		{"not paid", domain.ErrPaymentRequestNotRefundable, http.StatusUnprocessableEntity,
			`{"error":{"code":"PAYMENT_NOT_REFUNDABLE","message":"Hanya payment request yang sudah dibayar yang bisa di-refund"}}`},
		{"reference reused", domain.ErrReferenceReused, http.StatusUnprocessableEntity,
			`{"error":{"code":"IDEMPOTENCY_KEY_REUSED","message":"Idempotency-Key sudah dipakai untuk request dengan isi berbeda"}}`},
		// Dua jalan akun nonaktif: cek awal usecase, atau dinonaktifkan sebelum lock merchant.
		{"account disabled", domain.ErrUserInactive, http.StatusForbidden, disabled},
		{"disabled under lock", domain.ErrMerchantInactive, http.StatusForbidden, disabled},
		{"merchant gone", domain.ErrMerchantNotFound, http.StatusUnauthorized,
			`{"error":{"code":"UNAUTHORIZED","message":"Akun merchant tidak ditemukan"}}`},
		{"database down", errors.New("database down"), http.StatusInternalServerError,
			`{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.ErrorLevel)
			// Dibungkus seperti error asli, supaya pemetaan memakai errors.Is.
			service := &fakeRefundService{err: fmt.Errorf("refund: %w", tt.err)}
			router, bearer := newRefundRouter(t, service, zap.New(core))

			recorder := postRefund(router, "/api/v1/merchant/payments/"+paymentInvoice.ID.String()+"/refund", bearer, "")

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			wantLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantLogs = 1
			}
			if got := logs.FilterMessage("create refund failed").Len(); got != wantLogs {
				t.Errorf("error logs = %d, want %d", got, wantLogs)
			}
		})
	}
}

func TestCreateRefund_WithoutAuthOrIdempotencyIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	tests := []struct {
		name       string
		middleware []gin.HandlerFunc
	}{
		{name: "without Auth and Idempotency"},
		{name: "without Idempotency", middleware: []gin.HandlerFunc{middleware.Auth(tokens)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeRefundService{}
			router := gin.New()
			handlers := append(tt.middleware, (&refundHandler{refunds: service}).createFromDashboard)
			router.POST("/api/v1/merchant/payments/:id/refund", handlers...)

			recorder := postRefund(router, "/api/v1/merchant/payments/"+paymentInvoice.ID.String()+"/refund",
				newBearer(t, tokens, domain.RoleMerchant), "")

			if recorder.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
			}
			if service.got != nil {
				t.Errorf("Create called with %+v, want no call", service.got)
			}
		})
	}
}
