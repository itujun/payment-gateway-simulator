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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestMe(t *testing.T) {
	gin.SetMode(gin.TestMode)

	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	stored := domain.User{
		ID:           userID,
		Email:        "toko@example.com",
		PasswordHash: "$argon2id$secret",
		Role:         domain.RoleMerchant,
		IsActive:     true,
		CreatedAt:    time.Date(2026, 11, 11, 7, 30, 0, 0, time.UTC),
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
			name:        "profile from database",
			wantStatus:  http.StatusOK,
			wantBody:    `{"id":"01a1c995-c582-745e-93f8-4493a1388c86","email":"toko@example.com","role":"merchant","created_at":"2026-11-11T07:30:00Z"}`,
			wantNoStore: true,
		},
		{
			name:       "account no longer exists",
			serviceErr: domain.ErrUserNotFound,
			wantStatus: http.StatusUnauthorized,
			wantBody:   `{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`,
		},
		{
			name:       "account disabled",
			serviceErr: auth.ErrAccountDisabled,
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
			service := &fakeAuthService{user: stored, err: tt.serviceErr}
			router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service, AccessTokens: tokens})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := serveWithToken(router, http.MethodGet, "/api/v1/me", newBearerFor(t, tokens, userID, domain.RoleMerchant))

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			// ID yang dicari harus ID dari token, bukan dari input client lain.
			if service.calls != 1 || service.gotUserID != userID {
				t.Errorf("CurrentUser called %d times with %v, want once with %v", service.calls, service.gotUserID, userID)
			}
			if got := recorder.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			if got := logs.FilterMessage("get current user failed").Len() == 1; got != tt.wantErrorLog {
				t.Errorf("error logged = %v, want %v", got, tt.wantErrorLog)
			}
		})
	}
}

// Tanpa Auth tidak ada identitas, jadi handler menolak dengan 500 (bug server), bukan 401.
func TestMe_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeAuthService{}
	router := gin.New()
	router.GET("/me", (&authHandler{auth: service}).me)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/me", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if service.calls != 0 {
		t.Errorf("CurrentUser called %d times, want 0", service.calls)
	}
}
