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
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/payment"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

var checkoutUserID = uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c99")

// newCheckoutRouter merakit router asli dan mengembalikan bearer milik checkoutUserID (role user).
func newCheckoutRouter(t *testing.T, service *fakePaymentService, log *zap.Logger) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	router, err := NewRouter(log, Dependencies{
		RateLimiter:  allowAll{},
		Idempotency:  alwaysStart{},
		Payment:      service,
		AccessTokens: tokens,
		APIKeys:      paymentAPIKeys{},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, newBearerFor(t, tokens, checkoutUserID, domain.RoleUser)
}

func TestGetCheckout(t *testing.T) {
	paidAt := time.Date(2026, 11, 30, 3, 5, 0, 250000000, time.UTC)
	paid := paymentInvoice
	paid.Status = domain.PaymentRequestPaid
	paid.PaidByUserID = &checkoutUserID
	paid.PaidAt = &paidAt
	paid.Description = nil

	tests := []struct {
		name     string
		view     payment.CheckoutView
		wantBody string
	}{
		{
			name: "pending",
			view: payment.CheckoutView{Invoice: paymentInvoice, MerchantName: "TokoKopi"},
			wantBody: `{"payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","merchant_name":"TokoKopi",` +
				`"amount":"25000.50","currency":"IDR","description":"Kopi susu 2 gelas","status":"pending",` +
				`"expires_at":"2026-11-30T03:15:00.5Z","paid_at":null,"paid_by_me":false}`,
		},
		{
			name: "paid by me without description",
			view: payment.CheckoutView{Invoice: paid, MerchantName: "TokoKopi", PaidByMe: true},
			wantBody: `{"payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","merchant_name":"TokoKopi",` +
				`"amount":"25000.50","currency":"IDR","description":null,"status":"paid",` +
				`"expires_at":"2026-11-30T03:15:00.5Z","paid_at":"2026-11-30T03:05:00.25Z","paid_by_me":true}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakePaymentService{view: tt.view}
			router, bearer := newCheckoutRouter(t, service, zap.NewNop())
			recorder := serveWithToken(router, http.MethodGet, "/api/v1/payments/"+paymentInvoice.ID.String(), bearer)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body %s", recorder.Code, recorder.Body.String())
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s\nwant %s", got, tt.wantBody)
			}
			if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			// User dari access token, invoice dari path.
			if service.checkout == nil || service.checkout.userID != checkoutUserID || service.checkout.paymentID != paymentInvoice.ID {
				t.Errorf("GetCheckout call = %+v, want user %s, payment %s", service.checkout, checkoutUserID, paymentInvoice.ID)
			}
		})
	}
}

func TestGetCheckout_Errors(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		err      error
		wantCode int
		wantBody string
		wantCall bool
	}{
		{
			name:     "not a uuid",
			id:       "abc",
			wantCode: http.StatusBadRequest,
			wantBody: `{"error":{"code":"VALIDATION_ERROR","message":"ID payment request harus UUID"}}`,
		},
		{
			name:     "not found",
			id:       uuid.NewString(),
			err:      domain.ErrPaymentRequestNotFound,
			wantCode: http.StatusNotFound,
			wantBody: `{"error":{"code":"PAYMENT_NOT_FOUND","message":"Payment request tidak ditemukan"}}`,
			wantCall: true,
		},
		{
			name:     "database down",
			id:       uuid.NewString(),
			err:      errors.New("database down"),
			wantCode: http.StatusInternalServerError,
			wantBody: `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantCall: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.ErrorLevel)
			service := &fakePaymentService{viewErr: tt.err}
			router, bearer := newCheckoutRouter(t, service, zap.New(core))
			recorder := serveWithToken(router, http.MethodGet, "/api/v1/payments/"+tt.id, bearer)

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			if called := service.checkout != nil; called != tt.wantCall {
				t.Errorf("GetCheckout called = %v, want %v", called, tt.wantCall)
			}
			wantLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantLogs = 1
			}
			if got := logs.FilterMessage("get checkout failed").Len(); got != wantLogs {
				t.Errorf("error logs = %d, want %d", got, wantLogs)
			}
		})
	}
}

func TestGetCheckout_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakePaymentService{}
	router := gin.New()
	router.GET("/payments/:id", (&paymentHandler{payments: service}).getCheckout)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/payments/"+uuid.NewString(), nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if service.checkout != nil {
		t.Error("GetCheckout called, want 0 calls")
	}
}

// postPay mengirim POST /api/v1/payments/:id/pay tanpa body, dengan access token dan Idempotency-Key.
func postPay(router *gin.Engine, authorization, paymentID, idempotencyKey string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+paymentID+"/pay", nil)
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Idempotency-Key", idempotencyKey)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestPay(t *testing.T) {
	paidAt := time.Date(2026, 11, 30, 3, 5, 0, 250000000, time.UTC)
	paid := paymentInvoice
	paid.Status = domain.PaymentRequestPaid
	paid.PaidByUserID = &checkoutUserID
	paid.PaidAt = &paidAt
	service := &fakePaymentService{paid: domain.Checkout{
		Invoice:      paid,
		ReferenceID:  uuid.MustParse("5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c"),
		WalletID:     uuid.MustParse("0196b3f2-0000-7000-8000-00000000bbbb"),
		BalanceAfter: 7_499_950,
	}}
	router, bearer := newCheckoutRouter(t, service, zap.NewNop())

	recorder := postPay(router, bearer, paymentInvoice.ID.String(), "pay-1")

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", recorder.Code, recorder.Body.String())
	}
	want := `{"payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","status":"paid","amount":"25000.50",` +
		`"currency":"IDR","paid_at":"2026-11-30T03:05:00.25Z","reference_id":"5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c",` +
		`"wallet_id":"0196b3f2-0000-7000-8000-00000000bbbb","balance_after":"74999.50"}`
	if got := recorder.Body.String(); got != want {
		t.Errorf("body = %s\nwant %s", got, want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// Pembayar dari token, invoice dari path, reference dari middleware Idempotency. Nama endpoint
	// ditulis sebagai teks, bukan konstanta router, supaya salah ketik di router ketahuan.
	wantInput := payment.CheckoutInput{
		UserID:      checkoutUserID,
		PaymentID:   paymentInvoice.ID,
		ReferenceID: idempotency.Key{Subject: checkoutUserID.String(), Endpoint: "payment-checkout", Value: "pay-1"}.ReferenceID(),
	}
	if service.payWith == nil || *service.payWith != wantInput {
		t.Errorf("Checkout input = %+v, want %+v", service.payWith, wantInput)
	}
}

func TestPay_Errors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"not found", domain.ErrPaymentRequestNotFound, http.StatusNotFound,
			`{"error":{"code":"PAYMENT_NOT_FOUND","message":"Payment request tidak ditemukan"}}`},
		{"already paid", domain.ErrPaymentRequestAlreadyPaid, http.StatusConflict,
			`{"error":{"code":"PAYMENT_ALREADY_PAID","message":"Payment request sudah dibayar"}}`},
		{"expired", domain.ErrPaymentRequestExpired, http.StatusUnprocessableEntity,
			`{"error":{"code":"PAYMENT_EXPIRED","message":"Payment request sudah kedaluwarsa"}}`},
		{"insufficient balance", domain.ErrInsufficientBalance, http.StatusUnprocessableEntity,
			`{"error":{"code":"INSUFFICIENT_BALANCE","message":"Saldo tidak mencukupi"}}`},
		{"merchant disabled", domain.ErrMerchantInactive, http.StatusUnprocessableEntity,
			`{"error":{"code":"MERCHANT_INACTIVE","message":"Merchant sedang tidak dapat menerima pembayaran"}}`},
		{"merchant balance limit", domain.ErrBalanceLimitExceeded, http.StatusUnprocessableEntity,
			`{"error":{"code":"BALANCE_LIMIT_EXCEEDED","message":"Pembayaran melebihi batas saldo merchant"}}`},
		{"reference reused", domain.ErrReferenceReused, http.StatusUnprocessableEntity,
			`{"error":{"code":"IDEMPOTENCY_KEY_REUSED","message":"Idempotency-Key sudah dipakai untuk request dengan isi berbeda"}}`},
		{"payer disabled", domain.ErrUserInactive, http.StatusForbidden,
			`{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`},
		{"account gone", domain.ErrWalletNotFound, http.StatusUnauthorized,
			`{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`},
		{"database down", errors.New("database down"), http.StatusInternalServerError,
			`{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.ErrorLevel)
			// Dibungkus seperti error asli repository, supaya pemetaan memakai errors.Is.
			service := &fakePaymentService{payErr: fmt.Errorf("checkout: %w", tt.err)}
			router, bearer := newCheckoutRouter(t, service, zap.New(core))

			recorder := postPay(router, bearer, paymentInvoice.ID.String(), "pay-1")

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			wantLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantLogs = 1
			}
			if got := logs.FilterMessage("checkout failed").Len(); got != wantLogs {
				t.Errorf("error logs = %d, want %d", got, wantLogs)
			}
		})
	}
}

// ID yang bukan UUID ditolak handler sebelum usecase dipanggil.
func TestPay_InvalidID(t *testing.T) {
	service := &fakePaymentService{}
	router, bearer := newCheckoutRouter(t, service, zap.NewNop())

	recorder := postPay(router, bearer, "abc", "pay-1")

	want := `{"error":{"code":"VALIDATION_ERROR","message":"ID payment request harus UUID"}}`
	if recorder.Code != http.StatusBadRequest || recorder.Body.String() != want {
		t.Errorf("response = %d %s\nwant 400 %s", recorder.Code, recorder.Body.String(), want)
	}
	if service.payWith != nil {
		t.Errorf("Checkout called with %+v, want no call", service.payWith)
	}
}

func TestPay_WithoutAuthOrIdempotencyIsServerError(t *testing.T) {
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
			service := &fakePaymentService{}
			router := gin.New()
			handlers := append(tt.middleware, (&paymentHandler{payments: service}).pay)
			router.POST("/api/v1/payments/:id/pay", handlers...)

			recorder := postPay(router, newBearer(t, tokens, domain.RoleUser), paymentInvoice.ID.String(), "pay-1")

			if recorder.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
			}
			if service.payWith != nil {
				t.Errorf("Checkout called with %+v, want no call", service.payWith)
			}
		})
	}
}
