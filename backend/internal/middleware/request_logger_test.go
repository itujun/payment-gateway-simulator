package middleware

import (
	"context"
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
	if _, ok := fields["client_canceled"]; ok {
		t.Error("client_canceled is logged for a request the client did not cancel")
	}
}

// Baris request membawa pola route dan identitas yang ditambahkan middleware setelahnya (Auth,
// APIKey), supaya log bisa disaring per endpoint dan per user.
func TestRequestLogger_RouteAndIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	core, logs := observer.New(zapcore.DebugLevel)
	router := gin.New()
	router.Use(RequestID(), RequestLogger(zap.New(core)))
	// Meniru Auth: logger di context diganti logger yang membawa user_id.
	router.GET("/payments/:id", func(c *gin.Context) {
		ctx := c.Request.Context()
		c.Request = c.Request.WithContext(logger.WithContext(ctx, logger.FromContext(ctx).With(zap.String("user_id", "user-1"))))
		c.Status(http.StatusOK)
	})

	serveItems(router, "/payments/abc")
	serveItems(router, "/missing")

	entries := logs.FilterMessage("request completed").All()
	if len(entries) != 2 {
		t.Fatalf("got %d request lines, want 2", len(entries))
	}
	found := entries[0].ContextMap()
	if found["route"] != "/payments/:id" || found["path"] != "/payments/abc" || found["user_id"] != "user-1" ||
		found["request_id"] != testRequestID {
		t.Errorf("fields = %v, want route /payments/:id, path /payments/abc, user_id user-1, request_id %s",
			found, testRequestID)
	}
	missing := entries[1].ContextMap()
	if missing["route"] != "" || missing["status"] != int64(http.StatusNotFound) {
		t.Errorf("unmatched request: route = %q, status = %v, want empty route and 404", missing["route"], missing["status"])
	}
	if _, ok := missing["user_id"]; ok {
		t.Error("user_id leaked from the previous request")
	}
}

// Client yang menutup koneksi membatalkan context request; jawaban 500 yang menyusul bukan
// kerusakan server, jadi tidak boleh tercatat error.
func TestRequestLogger_ClientCanceled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router, logs := newLoggedRouter(func(c *gin.Context) { c.Status(http.StatusInternalServerError) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, "/items", nil))

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("got %d log lines, want 1", len(entries))
	}
	if entries[0].Level != zapcore.InfoLevel || entries[0].ContextMap()["client_canceled"] != true {
		t.Errorf("level = %v, fields = %v, want info with client_canceled true", entries[0].Level, entries[0].ContextMap())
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
