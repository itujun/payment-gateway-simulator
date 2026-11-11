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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeAuthService mencatat input dan mengembalikan hasil yang disiapkan test.
type fakeAuthService struct {
	user          domain.User
	err           error
	gotEmail      string
	gotPassword   string
	registerCalls int
}

func (f *fakeAuthService) Register(_ context.Context, email, password string) (domain.User, error) {
	f.registerCalls++
	f.gotEmail, f.gotPassword = email, password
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
			router, err := NewRouter(zap.NewNop(), Dependencies{Auth: service})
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
			if called := service.registerCalls > 0; called != tt.wantCalled {
				t.Errorf("service called = %v, want %v", called, tt.wantCalled)
			}
		})
	}
}

// Handler meneruskan input apa adanya; normalisasi dan validasi tugas usecase.
func TestRegister_PassesRawInputToService(t *testing.T) {
	gin.SetMode(gin.TestMode)

	service := &fakeAuthService{}
	router, err := NewRouter(zap.NewNop(), Dependencies{Auth: service})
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
	router, err := NewRouter(zap.New(core), Dependencies{Auth: service})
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
