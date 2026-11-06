package middleware

import (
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

		status := c.Writer.Status()
		// Hanya path: query string bisa memuat data sensitif.
		requestLogger.Log(levelForStatus(status), "request completed",
			zap.String("method", c.Request.Method),
			zap.String("path", c.Request.URL.Path),
			zap.Int("status", status),
			zap.Duration("latency", time.Since(start)),
			zap.String("client_ip", c.ClientIP()),
		)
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
