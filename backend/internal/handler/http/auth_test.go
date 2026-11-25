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
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeAuthService mencatat input dan mengembalikan hasil yang disiapkan test.
type fakeAuthService struct {
	user            domain.User
	registration    auth.MerchantRegistration
	loginResult     auth.LoginResult
	err             error
	gotEmail        string
	gotPassword     string
	gotBusinessName string
	gotRefreshToken string
	gotUserID       uuid.UUID
	calls           int
}

func (f *fakeAuthService) Register(_ context.Context, email, password string) (domain.User, error) {
	f.calls++
	f.gotEmail, f.gotPassword = email, password
	return f.user, f.err
}

func (f *fakeAuthService) RegisterMerchant(_ context.Context, email, password, businessName string) (auth.MerchantRegistration, error) {
	f.calls++
	f.gotEmail, f.gotPassword, f.gotBusinessName = email, password, businessName
	return f.registration, f.err
}

func (f *fakeAuthService) Login(_ context.Context, email, password string) (auth.LoginResult, error) {
	f.calls++
	f.gotEmail, f.gotPassword = email, password
	return f.loginResult, f.err
}

func (f *fakeAuthService) Refresh(_ context.Context, refreshToken string) (auth.LoginResult, error) {
	f.calls++
	f.gotRefreshToken = refreshToken
	return f.loginResult, f.err
}

func (f *fakeAuthService) Logout(_ context.Context, refreshToken string) error {
	f.calls++
	f.gotRefreshToken = refreshToken
	return f.err
}

func (f *fakeAuthService) CurrentUser(_ context.Context, userID uuid.UUID) (domain.User, error) {
	f.calls++
	f.gotUserID = userID
	return f.user, f.err
}

func TestRegister(t *testing.T) {
	gin.SetMode(gin.TestMode)

	registered := domain.User{
		ID:           uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86"),
		Email:        "juna@example.com",
		PasswordHash: "$argon2id$secret",
		Role:         domain.RoleUser,
		CreatedAt:    time.Date(2026, 11, 11, 7, 30, 0, 0, time.UTC),
	}

	tests := []struct {
		name       string
		body       string
		serviceErr error
		wantStatus int
		wantBody   string
		wantCalled bool
	}{
		{
			name:       "created",
			body:       `{"email":"juna@example.com","password":"rahasia123"}`,
			wantStatus: http.StatusCreated,
			wantBody:   `{"id":"01a1c995-c582-745e-93f8-4493a1388c86","email":"juna@example.com","role":"user","created_at":"2026-11-11T07:30:00Z"}`,
			wantCalled: true,
		},
		{
			name:       "role in body is ignored",
			body:       `{"email":"juna@example.com","password":"rahasia123","role":"admin"}`,
			wantStatus: http.StatusCreated,
			wantBody:   `{"id":"01a1c995-c582-745e-93f8-4493a1388c86","email":"juna@example.com","role":"user","created_at":"2026-11-11T07:30:00Z"}`,
			wantCalled: true,
		},
		{
			name:       "malformed JSON",
			body:       `{"email":`,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`,
		},
		{
			name:       "wrong field type",
			body:       `{"email":123,"password":"rahasia123"}`,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`,
		},
		{
			name:       "empty body",
			body:       ``,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`,
		},
		{
			name:       "invalid email",
			body:       `{"email":"bukan-email","password":"rahasia123"}`,
			serviceErr: auth.ErrInvalidEmail,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"Format email tidak valid"}}`,
			wantCalled: true,
		},
		{
			name:       "weak password",
			body:       `{"email":"juna@example.com","password":"pendek"}`,
			serviceErr: auth.ErrInvalidPassword,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"Password harus 8-128 karakter dan memuat minimal satu huruf dan satu angka"}}`,
			wantCalled: true,
		},
		{
			name:       "email already registered",
			body:       `{"email":"juna@example.com","password":"rahasia123"}`,
			serviceErr: domain.ErrEmailAlreadyExists,
			wantStatus: http.StatusConflict,
			wantBody:   `{"error":{"code":"EMAIL_ALREADY_EXISTS","message":"Email sudah terdaftar"}}`,
			wantCalled: true,
		},
		{
			name:       "unexpected error is hidden from client",
			body:       `{"email":"juna@example.com","password":"rahasia123"}`,
			serviceErr: errors.New("connection refused to 10.0.0.5"),
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeAuthService{user: registered, err: tt.serviceErr}
			router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(tt.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if called := service.calls > 0; called != tt.wantCalled {
				t.Errorf("service called = %v, want %v", called, tt.wantCalled)
			}
		})
	}
}

// Handler meneruskan input apa adanya; normalisasi dan validasi tugas usecase.
func TestRegister_PassesRawInputToService(t *testing.T) {
	gin.SetMode(gin.TestMode)

	service := &fakeAuthService{}
	router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	body := `{"email":"  Juna@Example.COM ","password":"rahasia123"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(body))
	router.ServeHTTP(httptest.NewRecorder(), request)

	if service.gotEmail != "  Juna@Example.COM " || service.gotPassword != "rahasia123" {
		t.Errorf("service got (%q, %q), want the raw request values", service.gotEmail, service.gotPassword)
	}
}

func TestRegister_LogsUnexpectedErrorWithoutPassword(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zapcore.DebugLevel)
	service := &fakeAuthService{err: errors.New("database is down")}
	router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	body := `{"email":"juna@example.com","password":"rahasia123"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(body))
	router.ServeHTTP(httptest.NewRecorder(), request)

	failures := logs.FilterMessage("register failed").All()
	if len(failures) != 1 {
		t.Fatalf("got %d register failure logs, want 1", len(failures))
	}
	if got := failures[0].ContextMap()["error"]; got != "database is down" {
		t.Errorf("logged error = %v, want %q", got, "database is down")
	}

	for _, entry := range logs.All() {
		for key, value := range entry.ContextMap() {
			if s, ok := value.(string); ok && strings.Contains(s, "rahasia123") {
				t.Errorf("log %q field %q contains the password", entry.Message, key)
			}
		}
	}
}

func TestRegisterMerchant(t *testing.T) {
	gin.SetMode(gin.TestMode)

	createdAt := time.Date(2026, 11, 11, 7, 30, 0, 0, time.UTC)
	registration := auth.MerchantRegistration{
		User: domain.User{
			ID:           uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86"),
			Email:        "kopi@example.com",
			PasswordHash: "$argon2id$secret",
			Role:         domain.RoleMerchant,
			CreatedAt:    createdAt,
		},
		Merchant: domain.Merchant{
			ID:                     uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c87"),
			BusinessName:           "Toko Kopi",
			APIKeyHash:             "stored-hash",
			APIKeyPrefix:           "pws_sk_AbCdEfGh",
			WebhookSecretEncrypted: "v1:stored-ciphertext",
			CreatedAt:              createdAt,
		},
		APIKey: "pws_sk_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg",
	}
	const body = `{"email":"kopi@example.com","password":"rahasia123","business_name":"Toko Kopi"}`

	tests := []struct {
		name       string
		body       string
		serviceErr error
		wantStatus int
		wantBody   string
		wantCalled bool
	}{
		{
			// Hash API key dan webhook secret tidak boleh ikut, jadi body dicek persis.
			name:       "created",
			body:       body,
			wantStatus: http.StatusCreated,
			wantBody: `{"user":{"id":"01a1c995-c582-745e-93f8-4493a1388c86","email":"kopi@example.com","role":"merchant","created_at":"2026-11-11T07:30:00Z"},` +
				`"merchant":{"id":"01a1c995-c582-745e-93f8-4493a1388c87","business_name":"Toko Kopi","api_key_prefix":"pws_sk_AbCdEfGh","created_at":"2026-11-11T07:30:00Z"},` +
				`"api_key":"pws_sk_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg"}`,
			wantCalled: true,
		},
		{
			name:       "malformed JSON",
			body:       `{"email":`,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`,
		},
		{
			name:       "invalid business name",
			body:       body,
			serviceErr: auth.ErrInvalidBusinessName,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"Nama bisnis harus 2-100 karakter dan tidak boleh memuat karakter kontrol"}}`,
			wantCalled: true,
		},
		{
			name:       "weak password",
			body:       body,
			serviceErr: auth.ErrInvalidPassword,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"Password harus 8-128 karakter dan memuat minimal satu huruf dan satu angka"}}`,
			wantCalled: true,
		},
		{
			name:       "email already registered",
			body:       body,
			serviceErr: domain.ErrEmailAlreadyExists,
			wantStatus: http.StatusConflict,
			wantBody:   `{"error":{"code":"EMAIL_ALREADY_EXISTS","message":"Email sudah terdaftar"}}`,
			wantCalled: true,
		},
		{
			name:       "unexpected error is hidden from client",
			body:       body,
			serviceErr: errors.New("connection refused to 10.0.0.5"),
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeAuthService{registration: registration, err: tt.serviceErr}
			router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register/merchant", strings.NewReader(tt.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if called := service.calls > 0; called != tt.wantCalled {
				t.Errorf("service called = %v, want %v", called, tt.wantCalled)
			}
			// no-store hanya wajib saat response membawa API key.
			wantCache := ""
			if tt.wantStatus == http.StatusCreated {
				wantCache = "no-store"
			}
			if got := recorder.Header().Get("Cache-Control"); got != wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, wantCache)
			}
		})
	}
}

func TestRegisterMerchant_PassesRawInputToService(t *testing.T) {
	gin.SetMode(gin.TestMode)

	service := &fakeAuthService{}
	router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	body := `{"email":" Kopi@Example.COM ","password":"rahasia123","business_name":"  Toko Kopi  "}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register/merchant", strings.NewReader(body))
	router.ServeHTTP(httptest.NewRecorder(), request)

	if service.gotEmail != " Kopi@Example.COM " || service.gotPassword != "rahasia123" || service.gotBusinessName != "  Toko Kopi  " {
		t.Errorf("service got (%q, %q, %q), want the raw request values",
			service.gotEmail, service.gotPassword, service.gotBusinessName)
	}
}

// Pesan log harus berbeda dari endpoint register user, supaya kegagalan bisa ditelusuri ke endpoint yang benar.
func TestRegisterMerchant_LogsUnexpectedErrorWithoutPassword(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zapcore.DebugLevel)
	service := &fakeAuthService{err: errors.New("database is down")}
	router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	body := `{"email":"kopi@example.com","password":"rahasia123","business_name":"Toko Kopi"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register/merchant", strings.NewReader(body))
	router.ServeHTTP(httptest.NewRecorder(), request)

	failures := logs.FilterMessage("register merchant failed").All()
	if len(failures) != 1 {
		t.Fatalf("got %d register merchant failure logs, want 1", len(failures))
	}
	if got := failures[0].ContextMap()["error"]; got != "database is down" {
		t.Errorf("logged error = %v, want %q", got, "database is down")
	}

	for _, entry := range logs.All() {
		for key, value := range entry.ContextMap() {
			if s, ok := value.(string); ok && strings.Contains(s, "rahasia123") {
				t.Errorf("log %q field %q contains the password", entry.Message, key)
			}
		}
	}
}

func TestLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	result := auth.LoginResult{
		User: domain.User{
			ID:           uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86"),
			Email:        "juna@example.com",
			PasswordHash: "$argon2id$secret",
			Role:         domain.RoleUser,
			IsActive:     true,
			CreatedAt:    time.Date(2026, 11, 11, 7, 30, 0, 0, time.UTC),
		},
		AccessToken:  token.AccessToken{Token: "header.payload.signature"},
		RefreshToken: token.RefreshToken{Token: "pws_rt_refresh-value", Hash: "stored-hash"},
	}
	const body = `{"email":"juna@example.com","password":"rahasia123"}`

	tests := []struct {
		name       string
		body       string
		serviceErr error
		wantStatus int
		wantBody   string
		wantCalled bool
	}{
		{
			// Refresh token dan hash-nya tidak boleh ada di body, jadi body dicek persis.
			name:       "ok",
			body:       body,
			wantStatus: http.StatusOK,
			wantBody: `{"access_token":"header.payload.signature","token_type":"Bearer","expires_in":900,` +
				`"user":{"id":"01a1c995-c582-745e-93f8-4493a1388c86","email":"juna@example.com","role":"user","created_at":"2026-11-11T07:30:00Z"}}`,
			wantCalled: true,
		},
		{
			name:       "malformed JSON",
			body:       `{"email":`,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`,
		},
		{
			name:       "invalid credentials",
			body:       body,
			serviceErr: auth.ErrInvalidCredentials,
			wantStatus: http.StatusUnauthorized,
			wantBody:   `{"error":{"code":"INVALID_CREDENTIALS","message":"Email atau password salah"}}`,
			wantCalled: true,
		},
		{
			name:       "account disabled",
			body:       body,
			serviceErr: auth.ErrAccountDisabled,
			wantStatus: http.StatusForbidden,
			wantBody:   `{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`,
			wantCalled: true,
		},
		{
			name:       "unexpected error is hidden from client",
			body:       body,
			serviceErr: errors.New("connection refused to 10.0.0.5"),
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeAuthService{loginResult: result, err: tt.serviceErr}
			router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(tt.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if called := service.calls > 0; called != tt.wantCalled {
				t.Errorf("service called = %v, want %v", called, tt.wantCalled)
			}
			// Cookie dan no-store hanya untuk login yang berhasil.
			wantCookies, wantCache := 0, ""
			if tt.wantStatus == http.StatusOK {
				wantCookies, wantCache = 1, "no-store"
			}
			if got := len(recorder.Result().Cookies()); got != wantCookies {
				t.Errorf("got %d cookies, want %d", got, wantCookies)
			}
			if got := recorder.Header().Get("Cache-Control"); got != wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, wantCache)
			}
		})
	}
}

// Atribut cookie adalah pertahanan utama refresh token, jadi dicek satu per satu.
func TestLogin_RefreshTokenCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, secure := range []bool{false, true} {
		t.Run(fmt.Sprintf("secure=%v", secure), func(t *testing.T) {
			service := &fakeAuthService{loginResult: auth.LoginResult{
				RefreshToken: token.RefreshToken{Token: "pws_rt_refresh-value"},
			}}
			router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service, SecureCookies: secure})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := httptest.NewRecorder()
			body := `{"email":"juna@example.com","password":"rahasia123"}`
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
			router.ServeHTTP(recorder, request)

			cookies := recorder.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("got %d cookies, want 1", len(cookies))
			}
			got := cookies[0]
			if got.Name != "refresh_token" || got.Value != "pws_rt_refresh-value" {
				t.Errorf("cookie = %s=%s, want refresh_token=pws_rt_refresh-value", got.Name, got.Value)
			}
			if got.Path != "/api/v1/auth" {
				t.Errorf("Path = %q, want %q", got.Path, "/api/v1/auth")
			}
			if want := int(token.RefreshTokenTTL / time.Second); got.MaxAge != want {
				t.Errorf("MaxAge = %d, want %d", got.MaxAge, want)
			}
			if !got.HttpOnly {
				t.Error("HttpOnly = false, want true")
			}
			if got.SameSite != http.SameSiteStrictMode {
				t.Errorf("SameSite = %v, want Strict", got.SameSite)
			}
			if got.Secure != secure {
				t.Errorf("Secure = %v, want %v", got.Secure, secure)
			}
		})
	}
}

func TestLogin_PassesRawInputToService(t *testing.T) {
	gin.SetMode(gin.TestMode)

	service := &fakeAuthService{}
	router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	body := `{"email":"  Juna@Example.COM ","password":"rahasia123"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	router.ServeHTTP(httptest.NewRecorder(), request)

	if service.gotEmail != "  Juna@Example.COM " || service.gotPassword != "rahasia123" {
		t.Errorf("service got (%q, %q), want the raw request values", service.gotEmail, service.gotPassword)
	}
}

func TestLogin_LogsUnexpectedErrorWithoutPassword(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zapcore.DebugLevel)
	service := &fakeAuthService{err: errors.New("database is down")}
	router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	body := `{"email":"juna@example.com","password":"rahasia123"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	router.ServeHTTP(httptest.NewRecorder(), request)

	failures := logs.FilterMessage("login failed").All()
	if len(failures) != 1 {
		t.Fatalf("got %d login failure logs, want 1", len(failures))
	}
	if got := failures[0].ContextMap()["error"]; got != "database is down" {
		t.Errorf("logged error = %v, want %q", got, "database is down")
	}

	for _, entry := range logs.All() {
		for key, value := range entry.ContextMap() {
			if s, ok := value.(string); ok && strings.Contains(s, "rahasia123") {
				t.Errorf("log %q field %q contains the password", entry.Message, key)
			}
		}
	}
}

func TestRefresh(t *testing.T) {
	gin.SetMode(gin.TestMode)

	result := auth.LoginResult{
		User: domain.User{
			ID:        uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86"),
			Email:     "juna@example.com",
			Role:      domain.RoleUser,
			IsActive:  true,
			CreatedAt: time.Date(2026, 11, 11, 7, 30, 0, 0, time.UTC),
		},
		AccessToken:  token.AccessToken{Token: "header.payload.signature"},
		RefreshToken: token.RefreshToken{Token: "pws_rt_new-value", Hash: "stored-hash"},
	}
	const invalidBody = `{"error":{"code":"INVALID_REFRESH_TOKEN","message":"Sesi tidak valid atau sudah berakhir, silakan login ulang"}}`

	// wantCookie: "new" = cookie diganti token baru, "cleared" = cookie dihapus, "" = tidak disentuh.
	tests := []struct {
		name       string
		cookie     *http.Cookie
		serviceErr error
		wantStatus int
		wantBody   string
		wantCalled bool
		wantCookie string
	}{
		{
			name:       "ok",
			cookie:     &http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"},
			wantStatus: http.StatusOK,
			wantBody: `{"access_token":"header.payload.signature","token_type":"Bearer","expires_in":900,` +
				`"user":{"id":"01a1c995-c582-745e-93f8-4493a1388c86","email":"juna@example.com","role":"user","created_at":"2026-11-11T07:30:00Z"}}`,
			wantCalled: true,
			wantCookie: "new",
		},
		{
			name:       "no cookie",
			wantStatus: http.StatusUnauthorized,
			wantBody:   invalidBody,
		},
		{
			name:       "empty cookie",
			cookie:     &http.Cookie{Name: "refresh_token", Value: ""},
			wantStatus: http.StatusUnauthorized,
			wantBody:   invalidBody,
		},
		{
			name:       "invalid or expired token",
			cookie:     &http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"},
			serviceErr: auth.ErrInvalidRefreshToken,
			wantStatus: http.StatusUnauthorized,
			wantBody:   invalidBody,
			wantCalled: true,
			wantCookie: "cleared",
		},
		{
			// Client tidak perlu tahu bedanya dengan token tidak valid.
			name:       "reused token",
			cookie:     &http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"},
			serviceErr: auth.ErrRefreshTokenReused,
			wantStatus: http.StatusUnauthorized,
			wantBody:   invalidBody,
			wantCalled: true,
			wantCookie: "cleared",
		},
		{
			name:       "account disabled",
			cookie:     &http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"},
			serviceErr: auth.ErrAccountDisabled,
			wantStatus: http.StatusForbidden,
			wantBody:   `{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`,
			wantCalled: true,
			wantCookie: "cleared",
		},
		{
			name:       "unexpected error keeps the cookie",
			cookie:     &http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"},
			serviceErr: errors.New("connection refused to 10.0.0.5"),
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeAuthService{loginResult: result, err: tt.serviceErr}
			router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
			if tt.cookie != nil {
				request.AddCookie(tt.cookie)
			}
			router.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if called := service.calls > 0; called != tt.wantCalled {
				t.Errorf("service called = %v, want %v", called, tt.wantCalled)
			}
			if tt.wantCalled && service.gotRefreshToken != "pws_rt_old-value" {
				t.Errorf("service got refresh token %q, want the cookie value", service.gotRefreshToken)
			}

			cookies := recorder.Result().Cookies()
			switch tt.wantCookie {
			case "new":
				if len(cookies) != 1 || cookies[0].Value != "pws_rt_new-value" || cookies[0].MaxAge <= 0 {
					t.Errorf("cookies = %v, want one refresh_token=pws_rt_new-value", cookies)
				}
			case "cleared":
				// Go membaca header Max-Age=0 sebagai MaxAge -1.
				if len(cookies) != 1 || cookies[0].Value != "" || cookies[0].MaxAge >= 0 {
					t.Errorf("cookies = %v, want one deleted refresh_token", cookies)
				}
			default:
				if len(cookies) != 0 {
					t.Errorf("cookies = %v, want none", cookies)
				}
			}

			wantCache := ""
			if tt.wantStatus == http.StatusOK {
				wantCache = "no-store"
			}
			if got := recorder.Header().Get("Cache-Control"); got != wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, wantCache)
			}
		})
	}
}

// Browser hanya menghapus cookie bila Name dan Path sama dengan saat disimpan.
// Diuji di setiap route yang menghapus cookie.
func TestClearedRefreshCookieMatchesLoginCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)

	routes := []struct {
		name       string
		path       string
		serviceErr error
	}{
		{name: "refresh", path: "/api/v1/auth/refresh", serviceErr: auth.ErrInvalidRefreshToken},
		{name: "logout", path: "/api/v1/auth/logout"},
	}

	for _, route := range routes {
		for _, secure := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s secure=%v", route.name, secure), func(t *testing.T) {
				service := &fakeAuthService{err: route.serviceErr}
				router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service, SecureCookies: secure})
				if err != nil {
					t.Fatalf("NewRouter: %v", err)
				}

				recorder := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodPost, route.path, nil)
				request.AddCookie(&http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"})
				router.ServeHTTP(recorder, request)

				cookies := recorder.Result().Cookies()
				if len(cookies) != 1 {
					t.Fatalf("got %d cookies, want 1", len(cookies))
				}
				got := cookies[0]
				if got.Name != "refresh_token" || got.Path != "/api/v1/auth" {
					t.Errorf("cookie = %s (Path %q), want refresh_token (Path %q)", got.Name, got.Path, "/api/v1/auth")
				}
				if !got.HttpOnly || got.SameSite != http.SameSiteStrictMode || got.Secure != secure {
					t.Errorf("HttpOnly=%v SameSite=%v Secure=%v, want true Strict %v", got.HttpOnly, got.SameSite, got.Secure, secure)
				}
			})
		}
	}
}

// Pemakaian ulang punya log warn sendiri (tanda pencurian), di luar log request.
// Nilai token tidak boleh ikut ke log.
func TestRefresh_Logging(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		serviceErr error
		wantLevel  zapcore.Level
		wantMsg    string
	}{
		{name: "reused token", serviceErr: auth.ErrRefreshTokenReused, wantLevel: zapcore.WarnLevel, wantMsg: "refresh token reuse detected"},
		{name: "unexpected error", serviceErr: errors.New("database is down"), wantLevel: zapcore.ErrorLevel, wantMsg: "refresh failed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			service := &fakeAuthService{err: tt.serviceErr}
			router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
			request.AddCookie(&http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"})
			router.ServeHTTP(httptest.NewRecorder(), request)

			entries := logs.FilterMessage(tt.wantMsg).All()
			if len(entries) != 1 {
				t.Fatalf("got %d %q logs, want 1", len(entries), tt.wantMsg)
			}
			if entries[0].Level != tt.wantLevel {
				t.Errorf("level = %v, want %v", entries[0].Level, tt.wantLevel)
			}

			for _, entry := range logs.All() {
				for key, value := range entry.ContextMap() {
					if s, ok := value.(string); ok && strings.Contains(s, "pws_rt_old-value") {
						t.Errorf("log %q field %q contains the refresh token", entry.Message, key)
					}
				}
			}
		})
	}
}

func TestLogout(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name        string
		cookie      *http.Cookie
		serviceErr  error
		wantStatus  int
		wantBody    string
		wantCalled  bool
		wantCleared bool
	}{
		{
			name:        "ok",
			cookie:      &http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"},
			wantStatus:  http.StatusNoContent,
			wantCalled:  true,
			wantCleared: true,
		},
		{
			// Tidak ada sesi yang perlu dicabut, tapi hasilnya tetap sama: user sudah logout.
			name:        "no cookie",
			wantStatus:  http.StatusNoContent,
			wantCleared: true,
		},
		{
			name:        "empty cookie",
			cookie:      &http.Cookie{Name: "refresh_token", Value: ""},
			wantStatus:  http.StatusNoContent,
			wantCleared: true,
		},
		{
			// Cookie dibiarkan, karena token masih berlaku di database dan user perlu bisa mencoba lagi.
			name:       "unexpected error keeps the cookie",
			cookie:     &http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"},
			serviceErr: errors.New("connection refused to 10.0.0.5"),
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeAuthService{err: tt.serviceErr}
			router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
			if tt.cookie != nil {
				request.AddCookie(tt.cookie)
			}
			router.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if called := service.calls > 0; called != tt.wantCalled {
				t.Errorf("service called = %v, want %v", called, tt.wantCalled)
			}
			if tt.wantCalled && service.gotRefreshToken != "pws_rt_old-value" {
				t.Errorf("service got refresh token %q, want the cookie value", service.gotRefreshToken)
			}

			cookies := recorder.Result().Cookies()
			if tt.wantCleared {
				// Go membaca header Max-Age=0 sebagai MaxAge -1.
				if len(cookies) != 1 || cookies[0].Value != "" || cookies[0].MaxAge >= 0 {
					t.Errorf("cookies = %v, want one deleted refresh_token", cookies)
				}
			} else if len(cookies) != 0 {
				t.Errorf("cookies = %v, want none", cookies)
			}
		})
	}
}

func TestLogout_LogsUnexpectedErrorWithoutToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zapcore.DebugLevel)
	service := &fakeAuthService{err: errors.New("database is down")}
	router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	request.AddCookie(&http.Cookie{Name: "refresh_token", Value: "pws_rt_old-value"})
	router.ServeHTTP(httptest.NewRecorder(), request)

	failures := logs.FilterMessage("logout failed").All()
	if len(failures) != 1 || failures[0].Level != zapcore.ErrorLevel {
		t.Fatalf("got %d %q logs, want 1 at error level", len(failures), "logout failed")
	}
	for _, entry := range logs.All() {
		for key, value := range entry.ContextMap() {
			if s, ok := value.(string); ok && strings.Contains(s, "pws_rt_old-value") {
				t.Errorf("log %q field %q contains the refresh token", entry.Message, key)
			}
		}
	}
}
