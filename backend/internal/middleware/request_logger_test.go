package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const testRequestID = "test-request-id"

func newLoggedRouter(handler gin.HandlerFunc) (*gin.Engine, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.DebugLevel)
	router := gin.New()
	router.Use(RequestID(), RequestLogger(zap.New(core)))
	router.GET("/items", handler)
	return router, logs
}

func serveItems(router *gin.Engine, target string) {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set(RequestIDHeader, testRequestID)
	router.ServeHTTP(httptest.NewRecorder(), request)
}

func TestRequestLogger_LevelFollowsStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name      string
		status    int
		wantLevel zapcore.Level
	}{
		{name: "success", status: http.StatusOK, wantLevel: zapcore.InfoLevel},
		{name: "client error", status: http.StatusBadRequest, wantLevel: zapcore.WarnLevel},
		{name: "server error", status: http.StatusServiceUnavailable, wantLevel: zapcore.ErrorLevel},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, logs := newLoggedRouter(func(c *gin.Context) { c.Status(tt.status) })

			serveItems(router, "/items")

			entries := logs.All()
			if len(entries) != 1 {
				t.Fatalf("got %d log lines, want 1", len(entries))
			}
			if entries[0].Level != tt.wantLevel {
				t.Errorf("level = %v, want %v", entries[0].Level, tt.wantLevel)
			}
		})
	}
}

func TestRequestLogger_Fields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router, logs := newLoggedRouter(func(c *gin.Context) { c.Status(http.StatusOK) })

	serveItems(router, "/items?token=secret")

	fields := logs.All()[0].ContextMap()
	if fields["request_id"] != testRequestID {
		t.Errorf("request_id = %v, want %q", fields["request_id"], testRequestID)
	}
	if fields["path"] != "/items" {
		t.Errorf("path = %v, want it without the query string", fields["path"])
	}
	if fields["method"] != http.MethodGet {
		t.Errorf("method = %v, want %s", fields["method"], http.MethodGet)
	}
	if fields["status"] != int64(http.StatusOK) {
		t.Errorf("status = %v, want %d", fields["status"], http.StatusOK)
	}
}

func TestRequestLogger_ContextLoggerCarriesRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router, logs := newLoggedRouter(func(c *gin.Context) {
		logger.FromContext(c.Request.Context()).Info("inside handler")
	})

	serveItems(router, "/items")

	entries := logs.FilterMessage("inside handler").All()
	if len(entries) != 1 {
		t.Fatalf("got %d handler log lines, want 1", len(entries))
	}
	if got := entries[0].ContextMap()["request_id"]; got != testRequestID {
		t.Errorf("request_id = %v, want %q", got, testRequestID)
	}
}
