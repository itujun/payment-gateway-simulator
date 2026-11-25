package httphandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// allowAll mengizinkan semua request: pengganti Redis di test yang tidak menguji rate limit.
type allowAll struct{}

func (allowAll) Allow(context.Context, ratelimit.Rule, string) (ratelimit.Result, error) {
	return ratelimit.Result{Allowed: true}, nil
}

// alwaysStart menganggap setiap request baru dan tidak menyimpan apa pun: pengganti Redis
// di test yang tidak menguji idempotency. Handler tetap mendapat reference_id dari middleware.
type alwaysStart struct{}

func (alwaysStart) Begin(context.Context, idempotency.Key, string) (idempotency.Outcome, error) {
	return idempotency.Outcome{State: idempotency.StateStarted, Lease: "test-lease"}, nil
}

func (alwaysStart) Complete(context.Context, idempotency.Key, string, idempotency.Response) error {
	return nil
}

func (alwaysStart) Release(context.Context, idempotency.Key, string) error { return nil }

func TestRouter(t *testing.T) {
	gin.SetMode(gin.TestMode)

	healthy := ReadinessCheck{Name: "healthy", Ping: func(context.Context) error { return nil }}
	broken := ReadinessCheck{Name: "broken", Ping: func(context.Context) error { return errors.New("secret detail") }}

	tests := []struct {
		name           string
		method         string
		path           string
		checks         []ReadinessCheck
		wantStatus     int
		wantBody       string
		wantRetryAfter string
	}{
		{
			name:       "health",
			method:     http.MethodGet,
			path:       "/api/v1/health",
			wantStatus: http.StatusOK,
			wantBody:   `{"status":"OK"}`,
		},
		{
			name:       "health stays up when a dependency is down",
			method:     http.MethodGet,
			path:       "/api/v1/health",
			checks:     []ReadinessCheck{broken},
			wantStatus: http.StatusOK,
			wantBody:   `{"status":"OK"}`,
		},
		{
			name:       "ready when all dependencies respond",
			method:     http.MethodGet,
			path:       "/api/v1/ready",
			checks:     []ReadinessCheck{healthy, healthy},
			wantStatus: http.StatusOK,
			wantBody:   `{"status":"OK"}`,
		},
		{
			name:           "not ready when a dependency is down",
			method:         http.MethodGet,
			path:           "/api/v1/ready",
			checks:         []ReadinessCheck{healthy, broken},
			wantStatus:     http.StatusServiceUnavailable,
			wantBody:       `{"error":{"code":"SERVICE_UNAVAILABLE","message":"Layanan belum siap"}}`,
			wantRetryAfter: retryAfterSeconds,
		},
		{
			name:       "unknown route",
			method:     http.MethodGet,
			path:       "/api/v1/unknown",
			wantStatus: http.StatusNotFound,
			wantBody:   `{"error":{"code":"NOT_FOUND","message":"Resource tidak ditemukan"}}`,
		},
		{
			name:       "wrong method",
			method:     http.MethodPost,
			path:       "/api/v1/health",
			wantStatus: http.StatusMethodNotAllowed,
			wantBody:   `{"error":{"code":"METHOD_NOT_ALLOWED","message":"Method tidak diizinkan"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, ReadinessChecks: tt.checks})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(tt.method, tt.path, nil))

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if got := recorder.Header().Get("Retry-After"); got != tt.wantRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tt.wantRetryAfter)
			}
		})
	}
}

func TestRouter_LogsPanicWithRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zapcore.DebugLevel)
	router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	router.GET("/panic", func(*gin.Context) { panic("boom") })

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/panic", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	wantBody := `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`
	if got := recorder.Body.String(); got != wantBody {
		t.Errorf("body = %s, want %s", got, wantBody)
	}

	requestID := recorder.Header().Get(middleware.RequestIDHeader)
	if requestID == "" {
		t.Fatal("expected a request ID on the panic response")
	}

	panics := logs.FilterMessage("panic recovered").All()
	if len(panics) != 1 {
		t.Fatalf("got %d panic log lines, want 1", len(panics))
	}
	fields := panics[0].ContextMap()
	if fields["request_id"] != requestID {
		t.Errorf("request_id = %v, want %q", fields["request_id"], requestID)
	}
	if stack, _ := fields["stack"].(string); !strings.Contains(stack, "TestRouter_LogsPanicWithRequestID") {
		t.Errorf("stack does not point at the panic site: %q", stack)
	}

	completed := logs.FilterMessage("request completed").All()
	if len(completed) != 1 {
		t.Fatalf("got %d request log lines, want 1", len(completed))
	}
	if got := completed[0].ContextMap()["status"]; got != int64(http.StatusInternalServerError) {
		t.Errorf("logged status = %v, want %d", got, http.StatusInternalServerError)
	}
}

func TestRouter_BodyLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// JSON yang valid tapi lebih besar dari maxBodyBytes, supaya yang menolak adalah batas ukuran,
	// bukan parser JSON.
	oversized := `{"email":"` + strings.Repeat("a", maxBodyBytes) + `","password":"x"}`

	tests := []struct {
		name string
		// chunked menghapus Content-Length, jadi middleware tidak bisa menolak lebih awal
		// dan batasnya ditegakkan saat handler membaca body.
		chunked bool
	}{
		{name: "content length over the limit"},
		{name: "chunked body over the limit", chunked: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeAuthService{}
			router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Auth: service})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(oversized))
			if tt.chunked {
				request.ContentLength = -1
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
			}
			wantBody := `{"error":{"code":"PAYLOAD_TOO_LARGE","message":"Body request terlalu besar"}}`
			if got := recorder.Body.String(); got != wantBody {
				t.Errorf("body = %s, want %s", got, wantBody)
			}
			if service.calls != 0 {
				t.Errorf("usecase called %d times, want 0", service.calls)
			}
		})
	}
}

func TestRouter_ClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name           string
		trustedProxies []string
		remoteAddr     string
		want           string
	}{
		{name: "no trusted proxy ignores the header", remoteAddr: "10.0.0.5:4000", want: "10.0.0.5"},
		{name: "trusted proxy forwards the client ip", trustedProxies: []string{"10.0.0.0/8"}, remoteAddr: "10.0.0.5:4000", want: "203.0.113.7"},
		{name: "untrusted sender cannot spoof", trustedProxies: []string{"10.0.0.0/8"}, remoteAddr: "198.51.100.9:4000", want: "198.51.100.9"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.InfoLevel)
			router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, TrustedProxies: tt.trustedProxies})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			request := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
			request.RemoteAddr = tt.remoteAddr
			request.Header.Set("X-Forwarded-For", "203.0.113.7")
			router.ServeHTTP(httptest.NewRecorder(), request)

			completed := logs.FilterMessage("request completed").All()
			if len(completed) != 1 {
				t.Fatalf("got %d request log lines, want 1", len(completed))
			}
			if got := completed[0].ContextMap()["client_ip"]; got != tt.want {
				t.Errorf("client_ip = %v, want %q", got, tt.want)
			}
		})
	}
}

func TestNewRouter_RejectsInvalidTrustedProxy(t *testing.T) {
	if _, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, TrustedProxies: []string{"caddy"}}); err == nil {
		t.Fatal("expected an error, got nil")
	}
}

// Dependency lain diisi, supaya error yang muncul benar-benar karena yang sedang diuji kosong.
func TestNewRouter_RequiresRateLimiter(t *testing.T) {
	if _, err := NewRouter(zap.NewNop(), Dependencies{Idempotency: alwaysStart{}}); err == nil {
		t.Fatal("expected an error, got nil")
	}
}

func TestNewRouter_RequiresIdempotencyStore(t *testing.T) {
	if _, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}}); err == nil {
		t.Fatal("expected an error, got nil")
	}
}
