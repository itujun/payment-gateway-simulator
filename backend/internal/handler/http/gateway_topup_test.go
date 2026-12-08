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
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const topupPath = "/api/v1/wallet/topup"

// fakeTopupService mengembalikan result atau err, dan mencatat input yang diterima.
// notification/notificationErr dikembalikan HandleNotification.
type fakeTopupService struct {
	result wallet.TopupResult
	err    error
	got    wallet.TopupInput
	calls  int

	// Untuk GetTopup: getResult/getErr dikembalikan, getUser dan getID dicatat.
	getResult wallet.TopupResult
	getErr    error
	getUser   uuid.UUID
	getID     uuid.UUID
	getCalls  int

	notification      wallet.NotificationResult
	notificationErr   error
	notificationBody  string
	notificationCalls int
}

func (f *fakeTopupService) CreateTopup(_ context.Context, in wallet.TopupInput) (wallet.TopupResult, error) {
	f.calls++
	f.got = in
	return f.result, f.err
}

func (f *fakeTopupService) GetTopup(_ context.Context, userID, topupID uuid.UUID) (wallet.TopupResult, error) {
	f.getCalls++
	f.getUser, f.getID = userID, topupID
	return f.getResult, f.getErr
}

func (f *fakeTopupService) HandleNotification(_ context.Context, body []byte) (wallet.NotificationResult, error) {
	f.notificationCalls++
	f.notificationBody = string(body)
	return f.notification, f.notificationErr
}

// newGatewayTopupRouter merakit router dengan top-up Midtrans menyala (service tidak nil) atau
// mati (service nil, seperti MIDTRANS_SERVER_KEY kosong).
func newGatewayTopupRouter(t *testing.T, log *zap.Logger, tokens *token.Manager, service TopupService) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router, err := NewRouter(log, Dependencies{
		RateLimiter:  allowAll{},
		Idempotency:  alwaysStart{},
		Wallet:       &fakeWalletService{},
		AccessTokens: tokens,
		Topup:        service,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router
}

func postGatewayTopup(router *gin.Engine, authorization, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, topupPath, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", authorization)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestCreateTopup(t *testing.T) {
	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	topupID := uuid.MustParse("0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f")
	created := time.Date(2026, 11, 28, 10, 15, 30, 482_913_000, time.UTC)
	result := wallet.TopupResult{
		Topup: domain.Topup{
			ID:        topupID,
			WalletID:  uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c87"),
			OrderID:   topupID.String(),
			Amount:    5_000_000,
			Status:    domain.TopupPending,
			CreatedAt: created,
		},
		Session: domain.PaymentSession{
			Token:       "66e4fa55-fdac-4ef9-91b5-733b97d1b862",
			RedirectURL: "https://app.sandbox.midtrans.com/snap/v4/redirection/66e4fa55-fdac-4ef9-91b5-733b97d1b862",
		},
		ExpiresAt: time.Date(2026, 11, 28, 11, 15, 30, 0, time.UTC),
	}

	tests := []struct {
		name         string
		serviceErr   error
		wantStatus   int
		wantBody     string
		wantNoStore  bool
		wantErrorLog string
	}{
		{
			name:       "pending topup with payment link",
			wantStatus: http.StatusCreated,
			wantBody: `{"topup_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",` +
				`"order_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",` +
				`"amount":"50000.00","currency":"IDR","status":"pending",` +
				`"snap_token":"66e4fa55-fdac-4ef9-91b5-733b97d1b862",` +
				`"redirect_url":"https://app.sandbox.midtrans.com/snap/v4/redirection/66e4fa55-fdac-4ef9-91b5-733b97d1b862",` +
				`"expires_at":"2026-11-28T11:15:30Z","created_at":"2026-11-28T10:15:30.482913Z"}`,
			wantNoStore: true,
		},
		{
			name:       "bad money format",
			serviceErr: domain.ErrInvalidMoney,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"Nominal harus angka rupiah tanpa tanda dan pemisah ribuan, maksimal dua desimal, mis. \"50000.00\""}}`,
		},
		{
			name:       "amount outside topup rules",
			serviceErr: domain.ErrInvalidTopupAmount,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"Nominal top-up harus rupiah utuh antara Rp10.000 dan Rp10.000.000"}}`,
		},
		{
			name:       "account disabled",
			serviceErr: domain.ErrUserInactive,
			wantStatus: http.StatusForbidden,
			wantBody:   `{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`,
		},
		{
			name:       "account gone",
			serviceErr: domain.ErrWalletNotFound,
			wantStatus: http.StatusUnauthorized,
			wantBody:   `{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`,
		},
		{
			// Detail Midtrans hanya di log: client cukup tahu harus mencoba lagi.
			name:         "payment gateway failed",
			serviceErr:   errors.Join(domain.ErrPaymentGatewayUnavailable, errors.New("HTTP 401: Unauthorized")),
			wantStatus:   http.StatusBadGateway,
			wantBody:     `{"error":{"code":"PAYMENT_GATEWAY_ERROR","message":"Layanan pembayaran sedang bermasalah, silakan coba lagi beberapa saat lagi"}}`,
			wantErrorLog: "create topup: payment gateway failed",
		},
		{
			name:         "unexpected error",
			serviceErr:   errors.New("connection refused"),
			wantStatus:   http.StatusInternalServerError,
			wantBody:     `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantErrorLog: "create topup failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.ErrorLevel)
			tokens := newTestTokens(t)
			service := &fakeTopupService{result: result, err: tt.serviceErr}
			router := newGatewayTopupRouter(t, zap.New(core), tokens, service)

			// Nominal berbeda dari result: membuktikan handler meneruskan isi body, bukan nilai tetap.
			res := postGatewayTopup(router, newBearerFor(t, tokens, userID, domain.RoleUser), `{"amount":"75000"}`)

			if res.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", res.Code, tt.wantStatus)
			}
			if got := res.Body.String(); got != tt.wantBody {
				t.Errorf("body =\n%s\nwant\n%s", got, tt.wantBody)
			}
			if got := res.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			if service.got != (wallet.TopupInput{UserID: userID, Amount: "75000"}) {
				t.Errorf("service input = %+v, want user %s amount 75000", service.got, userID)
			}
			if tt.wantErrorLog != "" && logs.FilterMessage(tt.wantErrorLog).Len() != 1 {
				t.Errorf("want one %q error log, got %v", tt.wantErrorLog, logs.All())
			}
			if tt.wantErrorLog == "" && logs.Len() != 0 {
				t.Errorf("unexpected error logs: %v", logs.All())
			}
		})
	}
}

// Pemilik top-up selalu dari access token: field lain di body diabaikan.
func TestCreateTopup_UserNotFromBody(t *testing.T) {
	tokens := newTestTokens(t)
	userID := uuid.New()
	service := &fakeTopupService{}
	router := newGatewayTopupRouter(t, zap.NewNop(), tokens, service)

	postGatewayTopup(router, newBearerFor(t, tokens, userID, domain.RoleUser),
		`{"amount":"50000","user_id":"`+uuid.NewString()+`","wallet_id":"`+uuid.NewString()+`"}`)

	if service.got.UserID != userID {
		t.Errorf("UserID = %s, want the token owner %s", service.got.UserID, userID)
	}
}

func TestCreateTopup_RejectsMalformedBody(t *testing.T) {
	for name, body := range map[string]string{
		"not json":         `{"amount":`,
		"amount as number": `{"amount":50000}`,
	} {
		t.Run(name, func(t *testing.T) {
			tokens := newTestTokens(t)
			service := &fakeTopupService{}
			router := newGatewayTopupRouter(t, zap.NewNop(), tokens, service)

			res := postGatewayTopup(router, newBearerFor(t, tokens, uuid.New(), domain.RoleUser), body)

			if res.Code != http.StatusBadRequest || errorCode(t, res) != "INVALID_REQUEST" {
				t.Errorf("got %d %s, want 400 INVALID_REQUEST", res.Code, res.Body)
			}
			if service.calls != 0 {
				t.Errorf("service called %d times, want 0", service.calls)
			}
		})
	}
}

// Tanpa service (MIDTRANS_SERVER_KEY kosong), route tidak ada sama sekali.
func TestCreateTopup_DisabledWithoutService(t *testing.T) {
	tokens := newTestTokens(t)
	router := newGatewayTopupRouter(t, zap.NewNop(), tokens, nil)

	res := postGatewayTopup(router, newBearerFor(t, tokens, uuid.New(), domain.RoleUser), `{"amount":"50000"}`)

	if res.Code != http.StatusNotFound || errorCode(t, res) != "NOT_FOUND" {
		t.Errorf("got %d %s, want 404 NOT_FOUND", res.Code, res.Body)
	}
}

// Handler yang dipasang tanpa Auth adalah bug penyusunan route: 500, bukan 201 untuk user nol.
func TestCreateTopup_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeTopupService{}
	router := gin.New()
	router.POST(topupPath, (&topupHandler{topups: service}).create)

	res := postGatewayTopup(router, "", `{"amount":"50000"}`)

	if res.Code != http.StatusInternalServerError || service.calls != 0 {
		t.Errorf("got %d with %d service calls, want 500 without calling the service", res.Code, service.calls)
	}
}

func getGatewayTopup(router *gin.Engine, authorization, id string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/wallet/topups/"+id, nil)
	request.Header.Set("Authorization", authorization)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestGetTopup(t *testing.T) {
	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	topupID := uuid.MustParse("0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f")
	paidAt := time.Date(2026, 11, 28, 10, 17, 2, 120_000_000, time.UTC)
	topup := domain.Topup{
		ID:        topupID,
		WalletID:  uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c87"),
		OrderID:   topupID.String(),
		Amount:    5_000_000,
		CreatedAt: time.Date(2026, 11, 28, 10, 15, 30, 482_913_000, time.UTC),
	}
	expires := time.Date(2026, 11, 28, 11, 15, 30, 0, time.UTC)
	withStatus := func(status domain.TopupStatus, paid *time.Time) wallet.TopupResult {
		t := topup
		t.Status, t.PaidAt = status, paid
		return wallet.TopupResult{Topup: t, ExpiresAt: expires}
	}
	const prefix = `{"topup_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",` +
		`"order_id":"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f","amount":"50000.00","currency":"IDR",`
	const suffix = `"expires_at":"2026-11-28T11:15:30Z",`

	tests := []struct {
		name         string
		result       wallet.TopupResult
		serviceErr   error
		wantStatus   int
		wantBody     string
		wantNoStore  bool
		wantErrorLog string
	}{
		{
			name:        "pending: paid_at null, no payment link",
			result:      withStatus(domain.TopupPending, nil),
			wantStatus:  http.StatusOK,
			wantBody:    prefix + `"status":"pending",` + suffix + `"paid_at":null,"created_at":"2026-11-28T10:15:30.482913Z"}`,
			wantNoStore: true,
		},
		{
			name:        "paid with paid_at",
			result:      withStatus(domain.TopupPaid, &paidAt),
			wantStatus:  http.StatusOK,
			wantBody:    prefix + `"status":"paid",` + suffix + `"paid_at":"2026-11-28T10:17:02.12Z","created_at":"2026-11-28T10:15:30.482913Z"}`,
			wantNoStore: true,
		},
		{
			// Termasuk top-up milik user lain: repository tidak membedakannya.
			name:       "not found or not owned",
			serviceErr: domain.ErrTopupNotFound,
			wantStatus: http.StatusNotFound,
			wantBody:   `{"error":{"code":"TOPUP_NOT_FOUND","message":"Top-up tidak ditemukan"}}`,
		},
		{
			name:         "unexpected error",
			serviceErr:   errors.New("connection refused"),
			wantStatus:   http.StatusInternalServerError,
			wantBody:     `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantErrorLog: "get topup failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.ErrorLevel)
			tokens := newTestTokens(t)
			service := &fakeTopupService{getResult: tt.result, getErr: tt.serviceErr}
			router := newGatewayTopupRouter(t, zap.New(core), tokens, service)

			res := getGatewayTopup(router, newBearerFor(t, tokens, userID, domain.RoleUser), topupID.String())

			if res.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", res.Code, tt.wantStatus)
			}
			if got := res.Body.String(); got != tt.wantBody {
				t.Errorf("body =\n%s\nwant\n%s", got, tt.wantBody)
			}
			if got := res.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			// Pemilik selalu dari access token, ID dari path.
			if service.getUser != userID || service.getID != topupID {
				t.Errorf("service got user %s id %s, want %s %s", service.getUser, service.getID, userID, topupID)
			}
			if tt.wantErrorLog != "" && logs.FilterMessage(tt.wantErrorLog).Len() != 1 {
				t.Errorf("want one %q error log, got %v", tt.wantErrorLog, logs.All())
			}
			if tt.wantErrorLog == "" && logs.Len() != 0 {
				t.Errorf("unexpected error logs: %v", logs.All())
			}
		})
	}
}

func TestGetTopup_InvalidIDNotSentToService(t *testing.T) {
	tokens := newTestTokens(t)
	service := &fakeTopupService{}
	router := newGatewayTopupRouter(t, zap.NewNop(), tokens, service)

	res := getGatewayTopup(router, newBearerFor(t, tokens, uuid.New(), domain.RoleUser), "bukan-uuid")

	if res.Code != http.StatusBadRequest || errorCode(t, res) != "VALIDATION_ERROR" || service.getCalls != 0 {
		t.Errorf("got %d %s with %d service calls, want 400 VALIDATION_ERROR without calling the service",
			res.Code, res.Body, service.getCalls)
	}
}

func TestGetTopup_DisabledWithoutService(t *testing.T) {
	tokens := newTestTokens(t)
	router := newGatewayTopupRouter(t, zap.NewNop(), tokens, nil)

	res := getGatewayTopup(router, newBearerFor(t, tokens, uuid.New(), domain.RoleUser), uuid.NewString())

	if res.Code != http.StatusNotFound || errorCode(t, res) != "NOT_FOUND" {
		t.Errorf("got %d %s, want 404 NOT_FOUND", res.Code, res.Body)
	}
}

func TestGetTopup_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeTopupService{}
	router := gin.New()
	router.GET("/api/v1/wallet/topups/:id", (&topupHandler{topups: service}).get)

	res := getGatewayTopup(router, "", uuid.NewString())

	if res.Code != http.StatusInternalServerError || service.getCalls != 0 {
		t.Errorf("got %d with %d service calls, want 500 without calling the service", res.Code, service.getCalls)
	}
}
