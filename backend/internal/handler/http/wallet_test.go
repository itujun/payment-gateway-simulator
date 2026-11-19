package httphandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeWalletService mencatat userID yang diminta dan mengembalikan hasil yang disiapkan test.
type fakeWalletService struct {
	wallet    domain.Wallet
	err       error
	gotUserID uuid.UUID
	calls     int
}

func (f *fakeWalletService) GetWallet(_ context.Context, userID uuid.UUID) (domain.Wallet, error) {
	f.calls++
	f.gotUserID = userID
	return f.wallet, f.err
}

func TestGetWallet(t *testing.T) {
	gin.SetMode(gin.TestMode)

	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	stored := domain.Wallet{
		ID:      uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c87"),
		UserID:  userID,
		Balance: 15_000_050,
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
			name:        "balance as decimal string",
			wantStatus:  http.StatusOK,
			wantBody:    `{"id":"01a1c995-c582-745e-93f8-4493a1388c87","balance":"150000.50","currency":"IDR"}`,
			wantNoStore: true,
		},
		{
			name:       "account no longer exists",
			serviceErr: domain.ErrWalletNotFound,
			wantStatus: http.StatusUnauthorized,
			wantBody:   `{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`,
		},
		{
			name:       "account disabled",
			serviceErr: domain.ErrUserInactive,
			wantStatus: http.StatusForbidden,
			wantBody:   `{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`,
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
			service := &fakeWalletService{wallet: stored, err: tt.serviceErr}
			router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Wallet: service, AccessTokens: tokens})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := serveWithToken(router, http.MethodGet, "/api/v1/wallet", newBearerFor(t, tokens, userID, domain.RoleUser))

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			// Wallet yang dibaca harus milik pemilik token, bukan pilihan client.
			if service.calls != 1 || service.gotUserID != userID {
				t.Errorf("GetWallet called %d times with %v, want once with %v", service.calls, service.gotUserID, userID)
			}
			if got := recorder.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			if got := logs.FilterMessage("get wallet failed").Len() == 1; got != tt.wantErrorLog {
				t.Errorf("error logged = %v, want %v", got, tt.wantErrorLog)
			}
		})
	}
}

// Tanpa Auth tidak ada identitas, jadi handler menolak dengan 500 (bug server), bukan 401.
func TestGetWallet_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeWalletService{}
	router := gin.New()
	router.GET("/wallet", (&walletHandler{wallets: service}).get)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/wallet", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if service.calls != 0 {
		t.Errorf("GetWallet called %d times, want 0", service.calls)
	}
}
