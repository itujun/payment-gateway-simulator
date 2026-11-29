//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/credential"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
)

const rotatePath = "/api/v1/merchant/api-key/rotate"

type flowRotatedKey struct {
	APIKey       string `json:"api_key"`
	APIKeyPrefix string `json:"api_key_prefix"`
}

// TestRotateAPIKeyFlow: TokoKopi merotasi API key dari dashboard dua kali. Setiap rotasi langsung
// mematikan key sebelumnya di APIKeyAuth, pintu yang nanti dipakai Payment API (T2.2).
func TestRotateAPIKeyFlow(t *testing.T) {
	flow := newAuthFlow(t)
	paymentAPI := flow.paymentAPI()

	original := flow.registerMerchant("toko@example.com")
	session := flow.login("toko@example.com")
	flow.expectAPIKey(paymentAPI, original, http.StatusOK, "1. key from registration")

	first := flow.rotate(session.access, "2. first rotation")
	flow.expectAPIKey(paymentAPI, original, http.StatusUnauthorized, "2. key from registration after rotation")
	flow.expectAPIKey(paymentAPI, first.APIKey, http.StatusOK, "2. first rotated key")

	second := flow.rotate(session.access, "3. second rotation")
	flow.expectAPIKey(paymentAPI, first.APIKey, http.StatusUnauthorized, "3. first rotated key after second rotation")
	flow.expectAPIKey(paymentAPI, second.APIKey, http.StatusOK, "3. second rotated key")

	// Database hanya menyimpan hash dan prefix dari key terakhir.
	var hash, prefix string
	err := flow.pool.QueryRow(t.Context(), "SELECT api_key_hash, api_key_prefix FROM merchants WHERE user_id = $1",
		session.user.ID).Scan(&hash, &prefix)
	if err != nil {
		t.Fatalf("query merchant: %v", err)
	}
	if hash != credential.HashAPIKey(second.APIKey) || prefix != second.APIKeyPrefix {
		t.Errorf("stored hash/prefix do not match the last rotated key (prefix %q, want %q)", prefix, second.APIKeyPrefix)
	}
}

func TestRotateAPIKeyFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	paymentAPI := flow.paymentAPI()

	t.Run("user account", func(t *testing.T) {
		flow.register("budi@example.com")
		budi := flow.login("budi@example.com")
		rec := flow.send(call{method: http.MethodPost, path: rotatePath, accessToken: budi.access})
		flow.expectRejected(rec, http.StatusForbidden, "FORBIDDEN", "user rotates")
	})

	t.Run("without token", func(t *testing.T) {
		rec := flow.send(call{method: http.MethodPost, path: rotatePath})
		flow.expectRejected(rec, http.StatusUnauthorized, "UNAUTHORIZED", "rotate without token")
	})

	// Rotasi hanya lewat JWT dashboard: API key tidak bisa dipakai untuk merotasi dirinya sendiri.
	t.Run("api key instead of access token", func(t *testing.T) {
		key := flow.registerMerchant("lain@example.com")
		rec := flow.send(call{method: http.MethodPost, path: rotatePath, accessToken: key})
		flow.expectRejected(rec, http.StatusUnauthorized, "UNAUTHORIZED", "rotate with api key")
		flow.expectAPIKey(paymentAPI, key, http.StatusOK, "api key still works")
	})

	t.Run("disabled merchant keeps its key", func(t *testing.T) {
		key := flow.registerMerchant("toko@example.com")
		session := flow.login("toko@example.com")
		if _, err := flow.pool.Exec(t.Context(), "UPDATE users SET is_active = false WHERE id = $1", session.user.ID); err != nil {
			t.Fatalf("disable merchant: %v", err)
		}

		// Access token masih berlaku sampai 15 menit, tapi repository membaca status terbaru.
		rec := flow.send(call{method: http.MethodPost, path: rotatePath, accessToken: session.access})
		flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "disabled merchant rotates")
		var hash string
		err := flow.pool.QueryRow(t.Context(), "SELECT api_key_hash FROM merchants WHERE user_id = $1", session.user.ID).Scan(&hash)
		if err != nil {
			t.Fatalf("query merchant: %v", err)
		}
		if hash != credential.HashAPIKey(key) {
			t.Error("api_key_hash changed for a disabled merchant")
		}
		// Key lama tidak dirotasi, tapi APIKeyAuth tetap menolak akun nonaktif.
		flow.expectAPIKey(paymentAPI, key, http.StatusForbidden, "disabled merchant uses its key")
	})
}

// paymentAPI adalah route uji di belakang APIKeyAuth dan RequireRole(merchant), dengan repository
// asli. Menjawab 200 bila key diterima. Dipakai alih-alih POST /api/v1/payments supaya pemeriksaan
// key tidak butuh body, Idempotency-Key, dan tidak membuat invoice.
func (f authFlow) paymentAPI() *gin.Engine {
	router := gin.New()
	router.GET("/payment-api", middleware.APIKeyAuth(postgres.NewMerchantRepository(f.pool)),
		middleware.RequireRole(domain.RoleMerchant), func(c *gin.Context) { c.Status(http.StatusOK) })
	return router
}

func (f authFlow) expectAPIKey(paymentAPI *gin.Engine, apiKey string, want int, step string) {
	f.t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/payment-api", nil)
	request.Header.Set("Authorization", "Bearer "+apiKey)
	recorder := httptest.NewRecorder()
	paymentAPI.ServeHTTP(recorder, request)
	if recorder.Code != want {
		f.t.Errorf("%s: status = %d, want %d; body: %s", step, recorder.Code, want, recorder.Body.String())
	}
}

// registerMerchant mendaftarkan merchant dan mengembalikan API key dari response register.
func (f authFlow) registerMerchant(email string) string {
	f.t.Helper()
	rec := f.send(call{method: http.MethodPost, path: "/api/v1/auth/register/merchant", body: map[string]string{
		"email": email, "password": flowPassword, "business_name": "TokoKopi",
	}})
	f.expect(rec, http.StatusCreated, "register merchant")
	return decode[struct {
		APIKey string `json:"api_key"`
	}](f.t, rec).APIKey
}

// rotate merotasi API key dan memeriksa bentuk response yang tampil sekali.
func (f authFlow) rotate(accessToken, step string) flowRotatedKey {
	f.t.Helper()
	rec := f.send(call{method: http.MethodPost, path: rotatePath, accessToken: accessToken})
	f.expect(rec, http.StatusOK, step)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Errorf("%s: Cache-Control = %q, want no-store", step, got)
	}
	key := decode[flowRotatedKey](f.t, rec)
	if !credential.HasAPIKeyPrefix(key.APIKey) || !strings.HasPrefix(key.APIKey, key.APIKeyPrefix) {
		f.t.Errorf("%s: api_key %q with prefix %q, want pws_sk_ key that starts with its prefix", step, key.APIKey, key.APIKeyPrefix)
	}
	return key
}
