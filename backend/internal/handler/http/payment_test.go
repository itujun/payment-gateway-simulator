package httphandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/payment"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakePaymentService mencatat input dan mengembalikan hasil yang disiapkan test.
type fakePaymentService struct {
	invoice domain.PaymentRequest
	err     error
	got     *payment.CreateInput

	view     payment.CheckoutView
	checkout *checkoutCall
	viewErr  error

	paid    domain.Checkout
	payErr  error
	payWith *payment.CheckoutInput

	page     payment.MerchantPaymentPage
	pageErr  error
	listWith *payment.ListForMerchantInput
}

// checkoutCall adalah argumen GetCheckout yang diterima fake.
type checkoutCall struct {
	userID, paymentID uuid.UUID
}

func (f *fakePaymentService) Create(_ context.Context, in payment.CreateInput) (domain.PaymentRequest, error) {
	f.got = &in
	return f.invoice, f.err
}

func (f *fakePaymentService) GetCheckout(_ context.Context, userID, paymentID uuid.UUID) (payment.CheckoutView, error) {
	f.checkout = &checkoutCall{userID: userID, paymentID: paymentID}
	return f.view, f.viewErr
}

func (f *fakePaymentService) ListForMerchant(_ context.Context, in payment.ListForMerchantInput) (payment.MerchantPaymentPage, error) {
	f.listWith = &in
	return f.page, f.pageErr
}

func (f *fakePaymentService) Checkout(_ context.Context, in payment.CheckoutInput) (domain.Checkout, error) {
	f.payWith = &in
	return f.paid, f.payErr
}

var (
	paymentMerchantUserID = uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	paymentInvoice        = domain.PaymentRequest{
		ID:          uuid.MustParse("0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f"),
		MerchantID:  uuid.MustParse("0196b3f2-0000-7000-8000-00000000aaaa"),
		Amount:      2_500_050,
		Description: new("Kopi susu 2 gelas"),
		CallbackURL: "https://toko.example/webhook",
		Status:      domain.PaymentRequestPending,
		ExpiresAt:   time.Date(2026, 11, 30, 3, 15, 0, 500000000, time.UTC),
		CreatedAt:   time.Date(2026, 11, 30, 3, 0, 0, 500000000, time.UTC),
	}
)

// paymentAPIKeys mengenal testAPIKey sebagai merchant milik paymentMerchantUserID.
type paymentAPIKeys struct{}

func (paymentAPIKeys) GetMerchantByAPIKeyHash(ctx context.Context, hash string) (domain.Merchant, error) {
	merchant, err := fakeAPIKeys{}.GetMerchantByAPIKeyHash(ctx, hash)
	merchant.UserID = paymentMerchantUserID
	return merchant, err
}

func newPaymentRouter(t *testing.T, service *fakePaymentService, publicAppURL string, log *zap.Logger) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	router, err := NewRouter(log, Dependencies{
		RateLimiter:  allowAll{},
		Idempotency:  alwaysStart{},
		Payment:      service,
		AccessTokens: tokens,
		APIKeys:      paymentAPIKeys{},
		PublicAppURL: publicAppURL,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, newBearerFor(t, tokens, paymentMerchantUserID, domain.RoleMerchant)
}

// paymentDoors adalah dua pintu create payment request beserta kredensialnya.
func paymentDoors(dashboardBearer string) map[string]string {
	return map[string]string{
		"/api/v1/payments":          "Bearer " + testAPIKey,
		"/api/v1/merchant/payments": dashboardBearer,
	}
}

func postPayment(router *gin.Engine, path, authorization, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Idempotency-Key", "order-1001")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestCreatePayment(t *testing.T) {
	const wantBody = `{"payment_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",` +
		`"merchant_id":"0196b3f2-0000-7000-8000-00000000aaaa","amount":"25000.50","currency":"IDR",` +
		`"description":"Kopi susu 2 gelas","callback_url":"https://toko.example/webhook","status":"pending",` +
		`"expires_at":"2026-11-30T03:15:00.5Z","created_at":"2026-11-30T03:00:00.5Z",` +
		`"checkout_url":"https://paywaysim.example/pay/0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f"}`

	service := &fakePaymentService{invoice: paymentInvoice}
	router, bearer := newPaymentRouter(t, service, "https://paywaysim.example", zap.NewNop())
	for path, authorization := range paymentDoors(bearer) {
		t.Run(path, func(t *testing.T) {
			service.got = nil
			// merchant_id di body harus diabaikan: merchant selalu pemilik kredensial.
			body := `{"amount":"25000.50","description":"Kopi susu 2 gelas","callback_url":"https://toko.example/webhook",` +
				`"expires_in":900,"merchant_id":"` + uuid.NewString() + `"}`
			recorder := postPayment(router, path, authorization, body)

			if recorder.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201; body %s", recorder.Code, recorder.Body.String())
			}
			if got := recorder.Body.String(); got != wantBody {
				t.Errorf("body = %s\nwant %s", got, wantBody)
			}
			if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			in := service.got
			if in == nil {
				t.Fatal("Create not called")
			}
			if in.MerchantUserID != paymentMerchantUserID || in.Amount != "25000.50" || in.Description != "Kopi susu 2 gelas" ||
				in.CallbackURL != "https://toko.example/webhook" || in.ExpiresIn == nil || *in.ExpiresIn != 900 {
				t.Errorf("Create input = %+v, want the body values for merchant %s", *in, paymentMerchantUserID)
			}
		})
	}
}

// Field opsional yang tidak dikirim sampai ke usecase sebagai nilai kosong: expires_in nil,
// bukan 0, supaya usecase memakai 24 jam.
func TestCreatePayment_OptionalFieldsOmitted(t *testing.T) {
	service := &fakePaymentService{invoice: domain.PaymentRequest{ID: paymentInvoice.ID, Amount: 1_000_000}}
	router, bearer := newPaymentRouter(t, service, "", zap.NewNop())

	recorder := postPayment(router, "/api/v1/merchant/payments", bearer, `{"amount":"10000"}`)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", recorder.Code, recorder.Body.String())
	}
	if in := service.got; in == nil || in.ExpiresIn != nil || in.Description != "" || in.CallbackURL != "" {
		t.Errorf("Create input = %+v, want empty optional fields and nil expires_in", in)
	}
	// Tanpa PUBLIC_APP_URL dan tanpa deskripsi, kedua field tetap ada dengan nilai null.
	for _, field := range []string{`"description":null`, `"checkout_url":null`} {
		if !strings.Contains(recorder.Body.String(), field) {
			t.Errorf("body %s does not contain %s", recorder.Body.String(), field)
		}
	}
}

// Bentuk body yang salah ditolak sebelum usecase.
func TestCreatePayment_InvalidBody(t *testing.T) {
	service := &fakePaymentService{}
	router, _ := newPaymentRouter(t, service, "", zap.NewNop())

	for name, body := range map[string]string{
		"broken json":          `{"amount":`,
		"amount as number":     `{"amount":25000.5}`,
		"expires_in fraction":  `{"amount":"10000","expires_in":900.5}`,
		"expires_in as string": `{"amount":"10000","expires_in":"900"}`,
	} {
		t.Run(name, func(t *testing.T) {
			service.got = nil
			recorder := postPayment(router, "/api/v1/payments", "Bearer "+testAPIKey, body)
			want := `{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`
			if recorder.Code != http.StatusBadRequest || recorder.Body.String() != want {
				t.Errorf("response = %d %s, want 400 %s", recorder.Code, recorder.Body.String(), want)
			}
			if service.got != nil {
				t.Error("Create called, want the body rejected first")
			}
		})
	}
}

func TestCreatePayment_Errors(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		wantStatus   int
		wantCode     string
		wantErrorLog bool
	}{
		{name: "invalid money", err: domain.ErrInvalidMoney, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "zero amount", err: domain.ErrInvalidAmount, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "description too long", err: payment.ErrInvalidDescription, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "callback not a url", err: callbackurl.ErrInvalid, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "callback needs https", err: callbackurl.ErrHTTPSRequired, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "callback to private target", err: callbackurl.ErrPrivateTarget, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "expires_in out of range", err: payment.ErrInvalidExpiresIn, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "no callback at all", err: payment.ErrCallbackURLRequired, wantStatus: http.StatusUnprocessableEntity, wantCode: "CALLBACK_URL_REQUIRED"},
		{name: "account disabled", err: domain.ErrUserInactive, wantStatus: http.StatusForbidden, wantCode: "ACCOUNT_DISABLED"},
		{name: "merchant gone", err: domain.ErrMerchantNotFound, wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED"},
		{name: "database error", err: errors.New("connection refused"), wantStatus: http.StatusInternalServerError, wantCode: "INTERNAL_ERROR", wantErrorLog: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.InfoLevel)
			router, _ := newPaymentRouter(t, &fakePaymentService{err: tt.err}, "", zap.New(core))

			recorder := postPayment(router, "/api/v1/payments", "Bearer "+testAPIKey, `{"amount":"10000"}`)

			if recorder.Code != tt.wantStatus || errorCode(t, recorder) != tt.wantCode {
				t.Errorf("response = %d %s, want %d %s", recorder.Code, recorder.Body.String(), tt.wantStatus, tt.wantCode)
			}
			if got := logs.FilterMessage("create payment request failed").Len() == 1; got != tt.wantErrorLog {
				t.Errorf("error logged = %v, want %v", got, tt.wantErrorLog)
			}
		})
	}
}

// Tanpa APIKeyAuth atau Auth tidak ada identitas, jadi handler menolak dengan 500 (bug server).
func TestCreatePayment_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakePaymentService{}
	router := gin.New()
	router.POST("/payments", (&paymentHandler{payments: service}).create)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(`{"amount":"10000"}`)))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if service.got != nil {
		t.Error("Create called, want 0 calls")
	}
}
