package middleware

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// parserFunc membuat fungsi biasa memenuhi AccessTokenParser,
// untuk kasus yang sulit dibuat dengan token.Manager asli.
type parserFunc func(raw string) (token.Claims, error)

func (f parserFunc) ParseAccessToken(raw string) (token.Claims, error) { return f(raw) }

// fixedClaims menerima token apa pun sebagai user dengan role tertentu.
func fixedClaims(role domain.Role) parserFunc {
	return func(string) (token.Claims, error) {
		return token.Claims{UserID: uuid.New(), Role: role}, nil
	}
}

func newTestManager(t *testing.T, fill byte) *token.Manager {
	t.Helper()
	manager, err := token.NewManager(bytes.Repeat([]byte{fill}, token.SecretSize))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return manager
}

func newAccessToken(t *testing.T, manager *token.Manager, userID uuid.UUID, role domain.Role) string {
	t.Helper()
	accessToken, err := manager.NewAccessToken(userID, role)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}
	return accessToken.Token
}

// withLogger menaruh logger observer di context, menggantikan RequestLogger.
func withLogger(core zapcore.Core) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request = c.Request.WithContext(logger.WithContext(c.Request.Context(), zap.New(core)))
		c.Next()
	}
}

func serve(router *gin.Engine, authorization string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	manager := newTestManager(t, 1)
	userID := uuid.New()
	valid := newAccessToken(t, manager, userID, domain.RoleMerchant)
	otherKey := newAccessToken(t, newTestManager(t, 2), userID, domain.RoleMerchant)

	tests := []struct {
		name          string
		authorization string
		wantStatus    int
		wantChallenge string
	}{
		{name: "valid token", authorization: "Bearer " + valid, wantStatus: http.StatusOK},
		{name: "scheme is case-insensitive", authorization: "bearer " + valid, wantStatus: http.StatusOK},
		{name: "missing header", wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer`},
		{name: "other scheme", authorization: "Basic dXNlcjpwYXNz", wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer`},
		{name: "scheme without token", authorization: "Bearer", wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer`},
		{name: "empty token", authorization: "Bearer ", wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer`},
		{name: "token without scheme", authorization: valid, wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer`},
		{name: "token signed with another key", authorization: "Bearer " + otherKey, wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer error="invalid_token"`},
		{name: "not a jwt", authorization: "Bearer not-a-jwt", wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer error="invalid_token"`},
		{name: "extra space before token", authorization: "Bearer  " + valid, wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer error="invalid_token"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var handlerCalled bool
			var got token.Claims
			router := gin.New()
			router.GET("/protected", Auth(manager), func(c *gin.Context) {
				handlerCalled = true
				got, _ = ClaimsFrom(c)
				c.Status(http.StatusOK)
			})

			recorder := serve(router, tt.authorization)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if challenge := recorder.Header().Get("WWW-Authenticate"); challenge != tt.wantChallenge {
				t.Errorf("WWW-Authenticate = %q, want %q", challenge, tt.wantChallenge)
			}
			if tt.wantStatus != http.StatusOK {
				if handlerCalled {
					t.Error("handler was called for a rejected request")
				}
				if !strings.Contains(recorder.Body.String(), `"code":"UNAUTHORIZED"`) {
					t.Errorf("body = %s, want code UNAUTHORIZED", recorder.Body.String())
				}
				return
			}
			want := token.Claims{UserID: userID, Role: domain.RoleMerchant}
			if got != want {
				t.Errorf("claims = %+v, want %+v", got, want)
			}
		})
	}
}

func TestAuth_ParserFailureIsNotUnauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zapcore.DebugLevel)
	failing := parserFunc(func(string) (token.Claims, error) {
		return token.Claims{}, errors.New("key store unavailable")
	})
	router := gin.New()
	router.GET("/protected", withLogger(core), Auth(failing), func(c *gin.Context) { c.Status(http.StatusOK) })

	recorder := serve(router, "Bearer anything")

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if challenge := recorder.Header().Get("WWW-Authenticate"); challenge != "" {
		t.Errorf("WWW-Authenticate = %q, want none: the token was not rejected", challenge)
	}
	if strings.Contains(recorder.Body.String(), "key store") {
		t.Errorf("body leaks the internal error: %s", recorder.Body.String())
	}
	if entries := logs.FilterMessage("parse access token failed").FilterLevelExact(zapcore.ErrorLevel); entries.Len() != 1 {
		t.Errorf("error log entries = %d, want 1", entries.Len())
	}
}

func TestAuth_Logging(t *testing.T) {
	gin.SetMode(gin.TestMode)

	manager := newTestManager(t, 1)
	userID := uuid.New()
	valid := newAccessToken(t, manager, userID, domain.RoleUser)
	otherKey := newAccessToken(t, newTestManager(t, 2), userID, domain.RoleUser)

	core, logs := observer.New(zapcore.DebugLevel)
	router := gin.New()
	router.GET("/protected", withLogger(core), Auth(manager), func(c *gin.Context) {
		logger.FromContext(c.Request.Context()).Info("inside handler")
		c.Status(http.StatusOK)
	})

	t.Run("handler logs carry user_id", func(t *testing.T) {
		serve(router, "Bearer "+valid)

		entries := logs.TakeAll()
		if len(entries) != 1 {
			t.Fatalf("log entries = %d, want 1", len(entries))
		}
		if got := entries[0].ContextMap()["user_id"]; got != userID.String() {
			t.Errorf("user_id = %v, want %s", got, userID)
		}
	})

	t.Run("rejected token is logged without its value", func(t *testing.T) {
		serve(router, "Bearer "+otherKey)

		entries := logs.TakeAll()
		if len(entries) != 1 || entries[0].Message != "access token rejected" || entries[0].Level != zapcore.InfoLevel {
			t.Fatalf("log entries = %+v, want one info 'access token rejected'", entries)
		}
		if _, ok := entries[0].ContextMap()["error"]; !ok {
			t.Error("rejection log has no error cause")
		}
		for key, value := range entries[0].ContextMap() {
			if text, ok := value.(string); ok && strings.Contains(text, otherKey) {
				t.Errorf("log field %q contains the token", key)
			}
		}
	})
}

func TestRequireRole(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		allowed    []domain.Role
		role       domain.Role
		wantStatus int
	}{
		{name: "allowed role", allowed: []domain.Role{domain.RoleMerchant}, role: domain.RoleMerchant, wantStatus: http.StatusOK},
		{name: "one of several allowed roles", allowed: []domain.Role{domain.RoleUser, domain.RoleAdmin}, role: domain.RoleAdmin, wantStatus: http.StatusOK},
		{name: "user on a merchant route", allowed: []domain.Role{domain.RoleMerchant}, role: domain.RoleUser, wantStatus: http.StatusForbidden},
		{name: "merchant on an admin route", allowed: []domain.Role{domain.RoleAdmin}, role: domain.RoleMerchant, wantStatus: http.StatusForbidden},
		{name: "admin is not a superuser", allowed: []domain.Role{domain.RoleUser}, role: domain.RoleAdmin, wantStatus: http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var handlerCalled bool
			router := gin.New()
			router.GET("/protected", Auth(fixedClaims(tt.role)), RequireRole(tt.allowed...), func(c *gin.Context) {
				handlerCalled = true
				c.Status(http.StatusOK)
			})

			recorder := serve(router, "Bearer anything")

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusForbidden {
				if handlerCalled {
					t.Error("handler was called for a forbidden role")
				}
				if !strings.Contains(recorder.Body.String(), `"code":"FORBIDDEN"`) {
					t.Errorf("body = %s, want code FORBIDDEN", recorder.Body.String())
				}
			}
		})
	}
}

func TestRequireRole_WithoutAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zapcore.DebugLevel)
	router := gin.New()
	router.GET("/protected", withLogger(core), RequireRole(domain.RoleUser), func(c *gin.Context) { c.Status(http.StatusOK) })

	recorder := serve(router, "Bearer anything")

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d: a missing Auth must not look like a forbidden role", recorder.Code, http.StatusInternalServerError)
	}
	if entries := logs.FilterMessage("RequireRole used without Auth").FilterLevelExact(zapcore.ErrorLevel); entries.Len() != 1 {
		t.Errorf("error log entries = %d, want 1", entries.Len())
	}
}

func TestRequireRole_PanicsOnInvalidSetup(t *testing.T) {
	tests := []struct {
		name    string
		allowed []domain.Role
	}{
		{name: "no roles"},
		{name: "unknown role", allowed: []domain.Role{domain.RoleUser, "superadmin"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("RequireRole did not panic")
				}
			}()
			RequireRole(tt.allowed...)
		})
	}
}
