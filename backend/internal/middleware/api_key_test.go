package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/credential"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// API key contoh berformat asli (pws_sk_ + 43 karakter base64url).
const testAPIKey = "pws_sk_Q2xhdWRlTGV2VGVzdEtleUZvclBheVdheVNpbTEyMw"

// fakeMerchants menjawab satu hash yang dikenal dan mencatat hash yang ditanyakan.
type fakeMerchants struct {
	known    domain.Merchant
	err      error
	asked    []string
	inactive bool
}

func (f *fakeMerchants) GetMerchantByAPIKeyHash(_ context.Context, hash string) (domain.Merchant, error) {
	f.asked = append(f.asked, hash)
	switch {
	case f.err != nil:
		return domain.Merchant{}, f.err
	case hash != f.known.APIKeyHash:
		return domain.Merchant{}, domain.ErrMerchantNotFound
	case f.inactive:
		return domain.Merchant{}, domain.ErrUserInactive
	}
	return f.known, nil
}

func newFakeMerchants() *fakeMerchants {
	return &fakeMerchants{known: domain.Merchant{
		ID:         uuid.New(),
		UserID:     uuid.New(),
		APIKeyHash: credential.HashAPIKey(testAPIKey),
	}}
}

func TestAPIKeyAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name          string
		authorization string
		inactive      bool
		wantStatus    int
		wantCode      string
		wantChallenge string
		// wantLookup: database ditanya. Token tanpa awalan API key harus ditolak tanpa query.
		wantLookup bool
	}{
		{name: "valid key", authorization: "Bearer " + testAPIKey, wantStatus: http.StatusOK, wantLookup: true},
		{name: "scheme is case-insensitive", authorization: "bearer " + testAPIKey, wantStatus: http.StatusOK, wantLookup: true},
		{name: "missing header", wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED", wantChallenge: `Bearer`},
		{name: "key without scheme", authorization: testAPIKey, wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED", wantChallenge: `Bearer`},
		{name: "other scheme", authorization: "Basic " + testAPIKey, wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED", wantChallenge: `Bearer`},
		{name: "unknown key", authorization: "Bearer pws_sk_unknown", wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED", wantChallenge: `Bearer error="invalid_token"`, wantLookup: true},
		{name: "access token instead of api key", authorization: "Bearer eyJhbGciOiJIUzI1NiJ9.e30.sig", wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED", wantChallenge: `Bearer error="invalid_token"`},
		{name: "prefix is case-sensitive", authorization: "Bearer PWS_SK_" + testAPIKey[len("pws_sk_"):], wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED", wantChallenge: `Bearer error="invalid_token"`},
		{name: "inactive merchant", authorization: "Bearer " + testAPIKey, inactive: true, wantStatus: http.StatusForbidden, wantCode: "ACCOUNT_DISABLED", wantLookup: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merchants := newFakeMerchants()
			merchants.inactive = tt.inactive
			var handlerCalled bool
			var got token.Claims
			router := gin.New()
			router.GET("/protected", APIKeyAuth(merchants), func(c *gin.Context) {
				handlerCalled = true
				got, _ = ClaimsFrom(c)
				c.Status(http.StatusOK)
			})

			recorder := serve(router, tt.authorization)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if challenge := recorder.Header().Get("WWW-Authenticate"); challenge != tt.wantChallenge {
				t.Errorf("WWW-Authenticate = %q, want %q", challenge, tt.wantChallenge)
			}
			if gotLookup := len(merchants.asked) > 0; gotLookup != tt.wantLookup {
				t.Errorf("database asked = %v, want %v", gotLookup, tt.wantLookup)
			}
			if tt.wantStatus != http.StatusOK {
				if handlerCalled {
					t.Error("handler was called for a rejected request")
				}
				if !strings.Contains(recorder.Body.String(), `"code":"`+tt.wantCode+`"`) {
					t.Errorf("body = %s, want code %s", recorder.Body.String(), tt.wantCode)
				}
				return
			}
			// Database hanya menerima hash, tidak pernah key aslinya.
			if want := credential.HashAPIKey(testAPIKey); merchants.asked[0] != want {
				t.Errorf("looked up %q, want hash %q", merchants.asked[0], want)
			}
			want := token.Claims{UserID: merchants.known.UserID, Role: domain.RoleMerchant}
			if got != want {
				t.Errorf("claims = %+v, want %+v", got, want)
			}
		})
	}
}

// Identitas dari API key harus bisa dipakai penjaga yang sama dengan JWT dashboard.
func TestAPIKeyAuth_WorksWithRequireRole(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		role       domain.Role
		wantStatus int
	}{
		{domain.RoleMerchant, http.StatusOK},
		{domain.RoleUser, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(string(tt.role), func(t *testing.T) {
			router := gin.New()
			router.GET("/protected", APIKeyAuth(newFakeMerchants()), RequireRole(tt.role), func(c *gin.Context) {
				c.Status(http.StatusOK)
			})
			if recorder := serve(router, "Bearer "+testAPIKey); recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
		})
	}
}

func TestAPIKeyAuth_DatabaseFailureIsNotUnauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zapcore.DebugLevel)
	merchants := newFakeMerchants()
	merchants.err = errors.New("connection refused")
	router := gin.New()
	router.GET("/protected", withLogger(core), APIKeyAuth(merchants), func(c *gin.Context) { c.Status(http.StatusOK) })

	recorder := serve(router, "Bearer "+testAPIKey)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if challenge := recorder.Header().Get("WWW-Authenticate"); challenge != "" {
		t.Errorf("WWW-Authenticate = %q, want none: the key was not rejected", challenge)
	}
	if strings.Contains(recorder.Body.String(), "connection refused") {
		t.Errorf("body leaks the internal error: %s", recorder.Body.String())
	}
	if entries := logs.FilterMessage("look up api key failed").FilterLevelExact(zapcore.ErrorLevel); entries.Len() != 1 {
		t.Errorf("error log entries = %d, want 1", entries.Len())
	}
}

func TestAPIKeyAuth_Logging(t *testing.T) {
	gin.SetMode(gin.TestMode)

	merchants := newFakeMerchants()
	core, logs := observer.New(zapcore.DebugLevel)
	router := gin.New()
	router.GET("/protected", withLogger(core), APIKeyAuth(merchants), func(c *gin.Context) {
		logger.FromContext(c.Request.Context()).Info("inside handler")
		c.Status(http.StatusOK)
	})

	t.Run("handler logs carry user_id and merchant_id", func(t *testing.T) {
		serve(router, "Bearer "+testAPIKey)

		entries := logs.TakeAll()
		if len(entries) != 1 {
			t.Fatalf("log entries = %d, want 1", len(entries))
		}
		fields := entries[0].ContextMap()
		if fields["user_id"] != merchants.known.UserID.String() || fields["merchant_id"] != merchants.known.ID.String() {
			t.Errorf("fields = %v, want user_id %s and merchant_id %s", fields, merchants.known.UserID, merchants.known.ID)
		}
	})

	t.Run("rejected key is logged without its value", func(t *testing.T) {
		const wrongKey = "pws_sk_wrong-key-value"
		serve(router, "Bearer "+wrongKey)

		entries := logs.TakeAll()
		if len(entries) != 1 || entries[0].Message != "api key rejected" || entries[0].Level != zapcore.InfoLevel {
			t.Fatalf("log entries = %+v, want one info 'api key rejected'", entries)
		}
		for key, value := range entries[0].ContextMap() {
			if text, ok := value.(string); ok && strings.Contains(text, wrongKey) {
				t.Errorf("log field %q contains the api key", key)
			}
		}
	})
}
