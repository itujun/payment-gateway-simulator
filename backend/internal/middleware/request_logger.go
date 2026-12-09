package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// RequestLogger mencatat satu baris log per request dan menaruh logger
// ber-request_id di context. Wajib dipasang setelah RequestID.
func RequestLogger(base *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		requestLogger := base.With(zap.String(requestIDKey, c.GetString(requestIDKey)))
		c.Request = c.Request.WithContext(logger.WithContext(c.Request.Context(), requestLogger))

		c.Next()

		// Logger dibaca ulang dari context: Auth dan APIKey menggantinya dengan logger yang membawa
		// user_id (dan merchant_id), jadi baris ini bisa disaring per user.
		ctx := c.Request.Context()
		status := c.Writer.Status()
		level := levelForStatus(status)
		fields := []zap.Field{
			zap.String("method", c.Request.Method),
			// Pola route (mis. /api/v1/payments/:id) untuk mengelompokkan per endpoint; kosong bila
			// tidak ada route yang cocok (404). Hanya path: query string bisa memuat data sensitif.
			zap.String("route", c.FullPath()),
			zap.String("path", c.Request.URL.Path),
			zap.Int("status", status),
			zap.Duration("latency", time.Since(start)),
			zap.String("client_ip", c.ClientIP()),
		}
		// Client yang pergi di tengah request bukan kerusakan server (lihat logFailure di handler).
		if errors.Is(ctx.Err(), context.Canceled) {
			level = zapcore.InfoLevel
			fields = append(fields, zap.Bool("client_canceled", true))
		}
		logger.FromContext(ctx).Log(level, "request completed", fields...)
	}
}

func levelForStatus(status int) zapcore.Level {
	switch {
	case status >= http.StatusInternalServerError:
		return zapcore.ErrorLevel
	case status >= http.StatusBadRequest:
		return zapcore.WarnLevel
	default:
		return zapcore.InfoLevel
	}
}
