package httphandler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/merchant"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeMerchantService mencatat apa yang diminta dan mengembalikan hasil yang disiapkan test.
type fakeMerchantService struct {
	key       domain.APIKey
	profile   domain.Merchant
	secret    string
	err       error
	gotUserID uuid.UUID
	calls     int
	// gotCallback nil berarti UpdateCallbackURL tidak dipanggil.
	gotCallback *string
}

func (f *fakeMerchantService) Profile(_ context.Context, userID uuid.UUID) (domain.Merchant, error) {
	f.calls++
	f.gotUserID = userID
	return f.profile, f.err
}

func (f *fakeMerchantService) UpdateCallbackURL(_ context.Context, userID uuid.UUID, raw string) (domain.Merchant, error) {
	f.calls++
	f.gotUserID, f.gotCallback = userID, &raw
	return f.profile, f.err
}

func (f *fakeMerchantService) WebhookSecret(_ context.Context, userID uuid.UUID) (string, error) {
	f.calls++
	f.gotUserID = userID
	if f.err != nil {
		return "", f.err
	}
	return f.secret, nil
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

var (
	profileUserID = uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	profileResult = domain.Merchant{
		ID:           uuid.MustParse("0196b3f2-0000-7000-8000-00000000aaaa"),
		UserID:       profileUserID,
		BusinessName: "TokoKopi",
		APIKeyHash:   "hash-yang-tidak-boleh-keluar",
		APIKeyPrefix: "pws_sk_Q2xhdWRl",
		// Secret terenkripsi juga tidak boleh keluar.
		WebhookSecretEncrypted: "v1:secret-yang-tidak-boleh-keluar",
		CallbackURL:            new("https://toko.example/webhook"),
		Balance:                2_500_050,
		CreatedAt:              time.Date(2026, 11, 30, 3, 0, 0, 500000000, time.UTC),
		UpdatedAt:              time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
	}
	profileBody = `{"merchant_id":"0196b3f2-0000-7000-8000-00000000aaaa","business_name":"TokoKopi",` +
		`"callback_url":"https://toko.example/webhook","api_key_prefix":"pws_sk_Q2xhdWRl","balance":"25000.50",` +
		`"currency":"IDR","created_at":"2026-11-30T03:00:00.5Z","updated_at":"2026-12-01T09:30:00Z"}`
)

func newMerchantRouter(t *testing.T, service *fakeMerchantService, log *zap.Logger) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	router, err := NewRouter(log, Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Merchant: service, AccessTokens: tokens})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, newBearerFor(t, tokens, profileUserID, domain.RoleMerchant)
}

func patchCallbackURL(router *gin.Engine, authorization, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPatch, "/api/v1/merchant/callback-url", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", authorization)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestMerchantProfile(t *testing.T) {
	service := &fakeMerchantService{profile: profileResult}
	router, bearer := newMerchantRouter(t, service, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, "/api/v1/merchant/profile", bearer)

	if recorder.Code != http.StatusOK || recorder.Body.String() != profileBody {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), profileBody)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if service.calls != 1 || service.gotUserID != profileUserID {
		t.Errorf("Profile called %d times for %s, want once for the token owner %s", service.calls, service.gotUserID, profileUserID)
	}
}

// Callback default yang belum diatur dikirim null, bukan teks kosong.
func TestMerchantProfile_WithoutCallback(t *testing.T) {
	profile := profileResult
	profile.CallbackURL = nil
	router, bearer := newMerchantRouter(t, &fakeMerchantService{profile: profile}, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, "/api/v1/merchant/profile", bearer)

	if !strings.Contains(recorder.Body.String(), `"callback_url":null`) {
		t.Errorf("body = %s, want callback_url null", recorder.Body.String())
	}
}

// Error akun sama untuk semua route dashboard merchant; hanya error lain yang dicatat.
func TestMerchantDashboard_AccountErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"account gone", domain.ErrMerchantNotFound, http.StatusUnauthorized,
			`{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`},
		{"account disabled", domain.ErrUserInactive, http.StatusForbidden,
			`{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`},
		{"database down", errors.New("connection refused"), http.StatusInternalServerError,
			`{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`},
	}
	routes := []struct {
		name, logMessage string
		send             func(router *gin.Engine, bearer string) *httptest.ResponseRecorder
	}{
		{"profile", "get merchant profile failed", func(router *gin.Engine, bearer string) *httptest.ResponseRecorder {
			return serveWithToken(router, http.MethodGet, "/api/v1/merchant/profile", bearer)
		}},
		{"callback", "update callback url failed", func(router *gin.Engine, bearer string) *httptest.ResponseRecorder {
			return patchCallbackURL(router, bearer, `{"callback_url":"https://toko.example/webhook"}`)
		}},
		{"webhook secret", "get webhook secret failed", func(router *gin.Engine, bearer string) *httptest.ResponseRecorder {
			return serveWithToken(router, http.MethodGet, webhookSecretPath, bearer)
		}},
	}
	for _, route := range routes {
		for _, tt := range tests {
			t.Run(route.name+" "+tt.name, func(t *testing.T) {
				core, logs := observer.New(zapcore.ErrorLevel)
				router, bearer := newMerchantRouter(t, &fakeMerchantService{err: fmt.Errorf("merchant: %w", tt.err)}, zap.New(core))

				recorder := route.send(router, bearer)

				if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
					t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
				}
				wantLogs := 0
				if tt.wantCode == http.StatusInternalServerError {
					wantLogs = 1
				}
				if got := logs.FilterMessage(route.logMessage).Len(); got != wantLogs {
					t.Errorf("error logs = %d, want %d", got, wantLogs)
				}
			})
		}
	}
}

func TestUpdateCallbackURL(t *testing.T) {
	service := &fakeMerchantService{profile: profileResult}
	router, bearer := newMerchantRouter(t, service, zap.NewNop())

	// merchant_id di body diabaikan: yang diubah selalu merchant pemilik token.
	recorder := patchCallbackURL(router, bearer, `{"callback_url":"  https://toko.example/webhook ","merchant_id":"`+uuid.NewString()+`"}`)

	if recorder.Code != http.StatusOK || recorder.Body.String() != profileBody {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), profileBody)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// Teks diteruskan mentah: usecase yang merapikan dan memeriksanya.
	if service.gotCallback == nil || *service.gotCallback != "  https://toko.example/webhook " || service.gotUserID != profileUserID {
		t.Errorf("UpdateCallbackURL(%s, %v), want the raw text for %s", service.gotUserID, service.gotCallback, profileUserID)
	}
}

func TestUpdateCallbackURL_Invalid(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		err      error
		wantBody string
	}{
		{"not JSON", `{"callback_url":`, nil,
			`{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`},
		{"not a string", `{"callback_url":5}`, nil,
			`{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`},
		{"empty", `{}`, merchant.ErrCallbackURLEmpty,
			`{"error":{"code":"VALIDATION_ERROR","message":"callback_url wajib diisi"}}`},
		{"http in production", `{"callback_url":"http://toko.example"}`, callbackurl.ErrHTTPSRequired,
			`{"error":{"code":"VALIDATION_ERROR","message":"callback_url wajib memakai https"}}`},
		{"private target", `{"callback_url":"https://10.0.0.5"}`, callbackurl.ErrPrivateTarget,
			`{"error":{"code":"VALIDATION_ERROR","message":"callback_url tidak boleh mengarah ke localhost atau alamat jaringan privat"}}`},
		{"invalid", `{"callback_url":"/webhook"}`, callbackurl.ErrInvalid,
			`{"error":{"code":"VALIDATION_ERROR","message":"callback_url harus URL http atau https lengkap dengan host, maksimal 2048 karakter, tanpa user:password"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeMerchantService{err: tt.err}
			router, bearer := newMerchantRouter(t, service, zap.NewNop())

			recorder := patchCallbackURL(router, bearer, tt.body)

			if recorder.Code != http.StatusBadRequest || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant 400 %s", recorder.Code, recorder.Body.String(), tt.wantBody)
			}
			// Body yang tidak bisa dibaca berhenti sebelum usecase.
			if tt.err == nil && service.calls != 0 {
				t.Errorf("UpdateCallbackURL called %d times, want 0", service.calls)
			}
		})
	}
}

func TestMerchantDashboard_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, route := range []struct {
		method  string
		handler func(*merchantHandler) gin.HandlerFunc
	}{
		{http.MethodGet, func(h *merchantHandler) gin.HandlerFunc { return h.profile }},
		{http.MethodPatch, func(h *merchantHandler) gin.HandlerFunc { return h.updateCallbackURL }},
		{http.MethodGet, func(h *merchantHandler) gin.HandlerFunc { return h.webhookSecret }},
	} {
		t.Run(route.method, func(t *testing.T) {
			service := &fakeMerchantService{}
			router := gin.New()
			router.Handle(route.method, "/merchant", route.handler(&merchantHandler{merchants: service}))

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(route.method, "/merchant", strings.NewReader(`{"callback_url":"https://toko.example"}`)))

			if recorder.Code != http.StatusInternalServerError || service.calls != 0 {
				t.Errorf("status = %d, calls = %d, want 500 without calling the usecase", recorder.Code, service.calls)
			}
		})
	}
}

const webhookSecretPath = "/api/v1/merchant/webhook-secret"

func TestWebhookSecret(t *testing.T) {
	service := &fakeMerchantService{secret: "whsec_c2VjcmV0LXRva28ta29waQ"}
	router, bearer := newMerchantRouter(t, service, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, webhookSecretPath, bearer)

	const want = `{"webhook_secret":"whsec_c2VjcmV0LXRva28ta29waQ"}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if service.calls != 1 || service.gotUserID != profileUserID {
		t.Errorf("WebhookSecret called %d times for %s, want once for the token owner %s", service.calls, service.gotUserID, profileUserID)
	}
}
