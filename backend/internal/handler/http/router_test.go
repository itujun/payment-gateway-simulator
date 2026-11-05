package httphandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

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
			router, err := NewRouter(tt.checks)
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
