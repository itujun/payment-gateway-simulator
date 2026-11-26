package httphandler

import (
	"errors"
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
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const topupSimulatedPath = "/api/v1/wallet/topup/simulated"

// newTopupRouter merakit router dengan top-up simulasi menyala (atau mati) dan fake service.
func newTopupRouter(t *testing.T, log *zap.Logger, tokens *token.Manager, service WalletService, enabled bool) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router, err := NewRouter(log, Dependencies{
		RateLimiter:          allowAll{},
		Idempotency:          alwaysStart{},
		Wallet:               service,
		AccessTokens:         tokens,
		EnableSimulatedTopup: enabled,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router
}

// postTopup mengirim POST /api/v1/wallet/topup/simulated dengan Idempotency-Key.
func postTopup(router *gin.Engine, authorization, idempotencyKey, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, topupSimulatedPath, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Idempotency-Key", idempotencyKey)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestSimulatedTopup(t *testing.T) {
	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	result := domain.SimulatedTopup{
		ReferenceID:  uuid.MustParse("5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c"),
		WalletID:     uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c87"),
		Amount:       5_000_000,
		BalanceAfter: 15_000_050,
		CreatedAt:    time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC),
	}

	tests := []struct {
		name         string
		serviceErr   error
		wantStatus   int
		wantBody     string
		wantNoStore  bool
		wantErrorLog bool
	}{
		{
			name:       "topup recorded",
			wantStatus: http.StatusCreated,
			wantBody: `{"reference_id":"5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c",` +
				`"wallet_id":"01a1c995-c582-745e-93f8-4493a1388c87",` +
				`"amount":"50000.00","balance_after":"150000.50","currency":"IDR",` +
				`"created_at":"2026-11-26T03:00:00Z"}`,
			wantNoStore: true,
		},
		{
			name:       "invalid amount format",
			serviceErr: domain.ErrInvalidMoney,
			wantStatus: http.StatusBadRequest,
			wantBody: `{"error":{"code":"VALIDATION_ERROR","message":` +
				`"Nominal harus angka rupiah tanpa tanda dan pemisah ribuan, maksimal dua desimal, mis. \"50000.00\""}}`,
		},
		{
			name:       "amount outside top-up rules",
			serviceErr: domain.ErrInvalidTopupAmount,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"Nominal top-up harus rupiah utuh antara Rp10.000 dan Rp10.000.000"}}`,
		},
		{
			name:       "balance limit",
			serviceErr: domain.ErrBalanceLimitExceeded,
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   `{"error":{"code":"BALANCE_LIMIT_EXCEEDED","message":"Top-up melebihi batas saldo wallet"}}`,
		},
		{
			// Backstop database harus terlihat sama persis dengan penolakan middleware Idempotency.
			name:       "reference reused",
			serviceErr: domain.ErrReferenceReused,
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   `{"error":{"code":"IDEMPOTENCY_KEY_REUSED","message":"Idempotency-Key sudah dipakai untuk request dengan isi berbeda"}}`,
		},
		{
			name:       "account disabled",
			serviceErr: domain.ErrUserInactive,
			wantStatus: http.StatusForbidden,
			wantBody:   `{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`,
		},
		{
			name:       "account no longer exists",
			serviceErr: domain.ErrWalletNotFound,
			wantStatus: http.StatusUnauthorized,
			wantBody:   `{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`,
		},
		{
			name:         "database error",
			serviceErr:   errors.New("connection refused"),
			wantStatus:   http.StatusInternalServerError,
			wantBody:     `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantErrorLog: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.InfoLevel)
			tokens := newTestTokens(t)
			service := &fakeWalletService{topup: result, err: tt.serviceErr}
			router := newTopupRouter(t, zap.New(core), tokens, service, true)

			recorder := postTopup(router, newBearerFor(t, tokens, userID, domain.RoleUser), "topup-1", `{"amount":"50000"}`)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if service.topupCalls != 1 {
				t.Errorf("SimulatedTopup called %d times, want 1", service.topupCalls)
			}
			if got := recorder.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			if got := logs.FilterMessage("simulated topup failed").Len() == 1; got != tt.wantErrorLog {
				t.Errorf("error logged = %v, want %v", got, tt.wantErrorLog)
			}
		})
	}
}

// Pemilik wallet hanya dari token dan reference_id hanya dari Idempotency-Key. Field yang
// mencoba mengisi keduanya lewat body harus diabaikan.
func TestSimulatedTopup_UserAndReferenceNotFromBody(t *testing.T) {
	tokens := newTestTokens(t)
	service := &fakeWalletService{}
	router := newTopupRouter(t, zap.NewNop(), tokens, service, true)

	userID := uuid.New()
	other := uuid.NewString()
	body := `{"amount":"50000.00","user_id":"` + other + `","wallet_id":"` + other + `","reference_id":"` + other + `"}`

	recorder := postTopup(router, newBearerFor(t, tokens, userID, domain.RoleUser), "topup-1", body)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	want := wallet.SimulatedTopupInput{
		UserID: userID,
		// Teks nominal diteruskan apa adanya; usecase yang membacanya.
		Amount: "50000.00",
		// Nama endpoint ditulis sebagai teks, bukan konstanta router, supaya salah ketik di router ketahuan.
		ReferenceID: idempotency.Key{Subject: userID.String(), Endpoint: "wallet-topup-simulated", Value: "topup-1"}.ReferenceID(),
	}
	if service.gotTopup != want {
		t.Errorf("SimulatedTopup got %+v, want %+v", service.gotTopup, want)
	}
}

// Nominal wajib string (bukan angka JSON, yang bisa dibulatkan client), dan body wajib JSON.
func TestSimulatedTopup_RejectsMalformedBody(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "amount as number", body: `{"amount":50000}`},
		{name: "not JSON", body: `amount=50000`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := newTestTokens(t)
			service := &fakeWalletService{}
			router := newTopupRouter(t, zap.NewNop(), tokens, service, true)

			recorder := postTopup(router, newBearer(t, tokens, domain.RoleUser), "topup-1", tt.body)

			if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != codeInvalidRequest {
				t.Errorf("status %d, body %s; want 400 %s", recorder.Code, recorder.Body.String(), codeInvalidRequest)
			}
			if service.topupCalls != 0 {
				t.Errorf("SimulatedTopup called %d times, want 0", service.topupCalls)
			}
		})
	}
}

// Flag mati (bawaan) berarti route tidak dipasang sama sekali: request yang sah pun dijawab 404,
// dan saldo tidak bisa bertambah tanpa pembayaran.
func TestSimulatedTopup_DisabledByDefault(t *testing.T) {
	tokens := newTestTokens(t)
	service := &fakeWalletService{}
	router := newTopupRouter(t, zap.NewNop(), tokens, service, false)

	recorder := postTopup(router, newBearer(t, tokens, domain.RoleUser), "topup-1", `{"amount":"50000"}`)

	if recorder.Code != http.StatusNotFound || errorCode(t, recorder) != codeNotFound {
		t.Errorf("status %d, body %s; want 404 %s", recorder.Code, recorder.Body.String(), codeNotFound)
	}
	if service.topupCalls != 0 {
		t.Errorf("SimulatedTopup called %d times, want 0", service.topupCalls)
	}
}

// Tanpa Auth atau Idempotency, handler tidak tahu pemilik wallet atau reference_id. Itu bug
// penyusunan route, jadi 500, dan saldo tidak boleh bertambah.
func TestSimulatedTopup_WithoutAuthOrIdempotencyIsServerError(t *testing.T) {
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
			service := &fakeWalletService{}
			router := gin.New()
			handlers := append(tt.middleware, (&walletHandler{wallets: service}).topupSimulated)
			router.POST(topupSimulatedPath, handlers...)

			recorder := postTopup(router, newBearer(t, tokens, domain.RoleUser), "topup-1", `{"amount":"50000"}`)

			if recorder.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
			}
			if service.topupCalls != 0 {
				t.Errorf("SimulatedTopup called %d times, want 0", service.topupCalls)
			}
		})
	}
}
