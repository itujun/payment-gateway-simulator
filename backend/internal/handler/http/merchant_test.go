package httphandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeMerchantService mencatat apa yang diminta dan mengembalikan hasil yang disiapkan test.
type fakeMerchantService struct {
	key       domain.APIKey
	err       error
	gotUserID uuid.UUID
	calls     int
}

func (f *fakeMerchantService) RotateAPIKey(_ context.Context, userID uuid.UUID) (domain.APIKey, error) {
	f.calls++
	f.gotUserID = userID
	if f.err != nil {
		return domain.APIKey{}, f.err
	}
	return f.key, nil
}

func TestRotateAPIKey(t *testing.T) {
	gin.SetMode(gin.TestMode)

	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	key := domain.APIKey{
		Plaintext: "pws_sk_Q2xhdWRlTGV2VGVzdEtleUZvclBheVdheVNpbTEyMw",
		Hash:      "hash-yang-tidak-boleh-keluar",
		Prefix:    "pws_sk_Q2xhdWRl",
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
			name:        "new key shown once",
			wantStatus:  http.StatusOK,
			wantBody:    `{"api_key":"pws_sk_Q2xhdWRlTGV2VGVzdEtleUZvclBheVdheVNpbTEyMw","api_key_prefix":"pws_sk_Q2xhdWRl"}`,
			wantNoStore: true,
		},
		{
			name:       "account no longer exists",
			serviceErr: domain.ErrMerchantNotFound,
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
			service := &fakeMerchantService{key: key, err: tt.serviceErr}
			router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Merchant: service, AccessTokens: tokens})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := serveWithToken(router, http.MethodPost, "/api/v1/merchant/api-key/rotate", newBearerFor(t, tokens, userID, domain.RoleMerchant))

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			// Key yang dirotasi harus milik pemilik token, bukan pilihan client.
			if service.calls != 1 || service.gotUserID != userID {
				t.Errorf("RotateAPIKey called %d times with %v, want once with %v", service.calls, service.gotUserID, userID)
			}
			if got := recorder.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			if got := logs.FilterMessage("rotate api key failed").Len() == 1; got != tt.wantErrorLog {
				t.Errorf("error logged = %v, want %v", got, tt.wantErrorLog)
			}
			if strings.Contains(recorder.Body.String(), key.Hash) {
				t.Error("response contains the stored hash")
			}
		})
	}
}

// Tanpa Auth tidak ada identitas, jadi handler menolak dengan 500 (bug server), bukan 401.
func TestRotateAPIKey_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeMerchantService{}
	router := gin.New()
	router.POST("/rotate", (&merchantHandler{merchants: service}).rotateAPIKey)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/rotate", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if service.calls != 0 {
		t.Errorf("RotateAPIKey called %d times, want 0", service.calls)
	}
}
