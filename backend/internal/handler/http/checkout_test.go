package httphandler

import (
	"errors"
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
