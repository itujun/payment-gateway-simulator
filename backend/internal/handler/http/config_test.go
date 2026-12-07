package httphandler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// TestConfig memastikan GET /api/v1/config melaporkan fitur yang SAMA dengan route yang benar-benar
// terpasang, untuk keempat kombinasi flag. Route opsional dicek tanpa token: terpasang → 401 dari
// Auth, tidak terpasang → 404.
func TestConfig(t *testing.T) {
	tests := []struct {
		name      string
		simulated bool
		midtrans  bool
		wantBody  string
	}{
		{"all off", false, false, `{"features":{"simulated_topup":false,"midtrans_topup":false}}`},
		{"simulated only", true, false, `{"features":{"simulated_topup":true,"midtrans_topup":false}}`},
		{"midtrans only", false, true, `{"features":{"simulated_topup":false,"midtrans_topup":true}}`},
		{"all on", true, true, `{"features":{"simulated_topup":true,"midtrans_topup":true}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := Dependencies{
				RateLimiter:          allowAll{},
				Idempotency:          alwaysStart{},
				Wallet:               &fakeWalletService{},
				EnableSimulatedTopup: tt.simulated,
			}
			if tt.midtrans {
				deps.Topup = &fakeTopupService{}
			}
			gin.SetMode(gin.TestMode)
			router, err := NewRouter(zap.NewNop(), deps)
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/config", nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if got := recorder.Header().Get("Cache-Control"); got != "public, max-age=60" {
				t.Errorf("Cache-Control = %q, want %q", got, "public, max-age=60")
			}

			routes := []struct {
				path    string
				present bool
			}{
				{"/api/v1/wallet/topup/simulated", tt.simulated},
				{"/api/v1/wallet/topup", tt.midtrans},
				{"/api/v1/webhooks/midtrans", tt.midtrans},
			}
			for _, r := range routes {
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, r.path, nil))
				// Webhook Midtrans tanpa Auth, jadi yang dicek cukup "bukan 404".
				mounted := recorder.Code != http.StatusNotFound
				if mounted != r.present {
					t.Errorf("POST %s: status %d, route mounted = %v, want %v", r.path, recorder.Code, mounted, r.present)
				}
			}
		})
	}
}
