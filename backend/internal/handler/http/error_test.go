package httphandler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestLogFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	canceledErr := fmt.Errorf("query wallet: %w", context.Canceled)
	tests := []struct {
		name         string
		clientGone   bool
		err          error
		wantLevel    zapcore.Level
		wantCanceled bool
	}{
		{name: "client went away", clientGone: true, err: canceledErr, wantLevel: zapcore.InfoLevel, wantCanceled: true},
		// Error canceled dari context lain (mis. shutdown) sementara client masih menunggu.
		{name: "canceled elsewhere", err: canceledErr, wantLevel: zapcore.ErrorLevel},
		// Client pergi, tetapi yang rusak database: tetap perlu diperiksa.
		{name: "real failure", clientGone: true, err: errors.New("connection refused"), wantLevel: zapcore.ErrorLevel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			ctx, cancel := context.WithCancel(logger.WithContext(context.Background(), zap.New(core)))
			defer cancel()
			if tt.clientGone {
				cancel()
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)

			logFailure(c, "get wallet failed", tt.err)

			entries := logs.FilterMessage("get wallet failed").All()
			if len(entries) != 1 {
				t.Fatalf("got %d log lines, want 1", len(entries))
			}
			_, canceled := entries[0].ContextMap()["client_canceled"]
			if entries[0].Level != tt.wantLevel || canceled != tt.wantCanceled {
				t.Errorf("level = %v, client_canceled = %v, want %v and %v",
					entries[0].Level, canceled, tt.wantLevel, tt.wantCanceled)
			}
		})
	}
}
