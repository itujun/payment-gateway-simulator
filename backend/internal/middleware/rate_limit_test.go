package middleware

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// limiterFunc membuat fungsi biasa memenuhi Limiter, pengganti Redis di test.
type limiterFunc func(ctx context.Context, rule ratelimit.Rule, subject string) (ratelimit.Result, error)

func (f limiterFunc) Allow(ctx context.Context, rule ratelimit.Rule, subject string) (ratelimit.Result, error) {
	return f(ctx, rule, subject)
}

var testRule = ratelimit.Rule{Name: "test", Limit: 5, Period: time.Minute}

// fixedSubject selalu mengembalikan key dan ok yang sama.
func fixedSubject(key string, ok bool) Subject {
	return func(*gin.Context) (string, bool) { return key, ok }
}

func TestRateLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name           string
		result         ratelimit.Result
		err            error
		subjectOK      bool
		wantStatus     int
		wantRetryAfter string
		wantCalled     bool
		wantLog        string
	}{
		{name: "allowed", result: ratelimit.Result{Allowed: true}, subjectOK: true, wantStatus: http.StatusOK, wantCalled: true},
		{name: "limited rounds retry up", result: ratelimit.Result{RetryAfter: 1200 * time.Millisecond}, subjectOK: true,
			wantStatus: http.StatusTooManyRequests, wantRetryAfter: "2", wantCalled: true, wantLog: "rate limited"},
		{name: "limited waits at least one second", result: ratelimit.Result{RetryAfter: 0}, subjectOK: true,
			wantStatus: http.StatusTooManyRequests, wantRetryAfter: "1", wantCalled: true, wantLog: "rate limited"},
		{name: "redis failure fails open", err: errors.New("connection refused"), subjectOK: true,
			wantStatus: http.StatusOK, wantCalled: true, wantLog: "rate limit check failed"},
		{name: "no subject skips the rule", wantStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			var called bool
			limiter := limiterFunc(func(_ context.Context, rule ratelimit.Rule, subject string) (ratelimit.Result, error) {
				called = true
				if rule != testRule || subject != "subject-key" {
					t.Errorf("Allow(%+v, %q), want (%+v, %q)", rule, subject, testRule, "subject-key")
				}
				return tt.result, tt.err
			})
			handlerRan := false
			router := gin.New()
			router.GET("/", withLogger(core), RateLimit(limiter, testRule, fixedSubject("subject-key", tt.subjectOK)),
				func(c *gin.Context) {
					handlerRan = true
					c.Status(http.StatusOK)
				})

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if called != tt.wantCalled {
				t.Errorf("limiter called = %v, want %v", called, tt.wantCalled)
			}
			if got := recorder.Header().Get("Retry-After"); got != tt.wantRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tt.wantRetryAfter)
			}
			if wantHandler := tt.wantStatus == http.StatusOK; handlerRan != wantHandler {
				t.Errorf("handler ran = %v, want %v", handlerRan, wantHandler)
			}
			if tt.wantStatus == http.StatusTooManyRequests {
				if want := `{"error":{"code":"RATE_LIMITED","message":"Terlalu banyak request, coba lagi nanti"}}`; recorder.Body.String() != want {
					t.Errorf("body = %s, want %s", recorder.Body.String(), want)
				}
			}
			if tt.wantLog != "" && logs.FilterMessage(tt.wantLog).FilterField(zap.String("rule", "test")).Len() != 1 {
				t.Errorf("want one log %q with rule=test, got %v", tt.wantLog, logs.All())
			}
		})
	}
}

func TestRateLimit_InvalidRulePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("RateLimit with an invalid rule did not panic")
		}
	}()
	RateLimit(limiterFunc(nil), ratelimit.Rule{Name: "test"}, ByClientIP)
}

func TestByClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.RemoteAddr = "203.0.113.7:51234"

	if key, ok := ByClientIP(c); !ok || key != "203.0.113.7" {
		t.Errorf("ByClientIP = (%q, %v), want (%q, true)", key, ok, "203.0.113.7")
	}
}

func TestByUser(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("after Auth", func(t *testing.T) {
		userID := uuid.New()
		var key string
		var ok bool
		router := gin.New()
		router.GET("/", Auth(parserFunc(func(string) (token.Claims, error) {
			return token.Claims{UserID: userID, Role: domain.RoleUser}, nil
		})), func(c *gin.Context) { key, ok = ByUser(c) })

		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Header.Set("Authorization", "Bearer any")
		router.ServeHTTP(httptest.NewRecorder(), request)

		if !ok || key != userID.String() {
			t.Errorf("ByUser = (%q, %v), want (%q, true)", key, ok, userID)
		}
	})

	t.Run("without Auth", func(t *testing.T) {
		core, logs := observer.New(zapcore.DebugLevel)
		var ok bool
		router := gin.New()
		router.GET("/", withLogger(core), func(c *gin.Context) { _, ok = ByUser(c) })

		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

		if ok {
			t.Error("ByUser ok = true without Auth")
		}
		if logs.FilterMessage("ByUser used without Auth").FilterLevelExact(zapcore.ErrorLevel).Len() != 1 {
			t.Errorf("want one error log, got %v", logs.All())
		}
	})
}

func TestByEmail(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Hasil `printf '%s' 'juna@example.com' | sha256sum`.
	const junaKey = "10a0c91811f6a8a45b82745d5ef3e2c3eb2ed4d1892c1bacd15182aa67718c49"

	tests := []struct {
		name   string
		body   string
		wantOK bool
	}{
		{name: "email", body: `{"email":"juna@example.com","password":"rahasia123"}`, wantOK: true},
		{name: "email is normalized", body: `{"email":"  Juna@Example.COM ","password":"rahasia123"}`, wantOK: true},
		{name: "missing email", body: `{"password":"rahasia123"}`},
		{name: "blank email", body: `{"email":"   "}`},
		{name: "email is not a string", body: `{"email":123}`},
		{name: "not json", body: `email=juna@example.com`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var key string
			var ok bool
			var handlerBody string
			router := gin.New()
			router.POST("/", func(c *gin.Context) {
				key, ok = ByEmail(c)
				body, err := io.ReadAll(c.Request.Body)
				if err != nil {
					t.Errorf("handler read body: %v", err)
				}
				handlerBody = string(body)
			})

			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body)))

			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if handlerBody != tt.body {
				t.Errorf("handler read %q, want the original body %q", handlerBody, tt.body)
			}
			if tt.wantOK && key != junaKey {
				t.Errorf("key = %q, want %q", key, junaKey)
			}
		})
	}
}

func TestByEmail_BodyOverLimitStillFailsInHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var ok bool
	var handlerErr error
	router := gin.New()
	router.POST("/", BodyLimit(10), func(c *gin.Context) {
		key, found := ByEmail(c)
		ok = found && key != ""
		_, handlerErr = io.ReadAll(c.Request.Body)
	})

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"email":"juna@example.com"}`))
	request.ContentLength = -1 // chunked: lolos cek Content-Length, dipotong MaxBytesReader
	router.ServeHTTP(httptest.NewRecorder(), request)

	if ok {
		t.Error("ByEmail ok = true for a body over the limit")
	}
	if maxErr := (*http.MaxBytesError)(nil); !errors.As(handlerErr, &maxErr) {
		t.Errorf("handler read error = %v, want *http.MaxBytesError", handlerErr)
	}
}
