// Package logger menyiapkan zap dan membawa logger per request lewat context.
package logger

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type contextKey struct{}

// New membuat logger JSON di production dan logger mudah dibaca di development.
func New(isProduction bool) (*zap.Logger, error) {
	logger, err := newConfig(isProduction).Build()
	if err != nil {
		return nil, fmt.Errorf("build logger: %w", err)
	}
	return logger, nil
}

func newConfig(isProduction bool) zap.Config {
	cfg := zap.NewDevelopmentConfig()
	if isProduction {
		cfg = zap.NewProductionConfig()
	}
	cfg.EncoderConfig.EncodeTime = encodeTimeUTC
	// Sampling bawaan production membuang log yang berulang, padahal
	// log transaksi harus lengkap saat dipakai menelusuri masalah.
	cfg.Sampling = nil
	// Stack otomatis hanya menunjuk ke middleware. Panic mencatat stack-nya sendiri.
	cfg.DisableStacktrace = true
	return cfg
}

func encodeTimeUTC(t time.Time, encoder zapcore.PrimitiveArrayEncoder) {
	encoder.AppendString(t.UTC().Format(time.RFC3339Nano))
}

// WithContext menyimpan logger di context.
func WithContext(ctx context.Context, logger *zap.Logger) context.Context {
	return context.WithValue(ctx, contextKey{}, logger)
}

// FromContext mengambil logger dari context. Bila tidak ada, hasilnya
// logger yang tidak menulis apa pun, supaya pemanggil tidak perlu cek nil.
func FromContext(ctx context.Context) *zap.Logger {
	if logger, ok := ctx.Value(contextKey{}).(*zap.Logger); ok {
		return logger
	}
	return zap.NewNop()
}
