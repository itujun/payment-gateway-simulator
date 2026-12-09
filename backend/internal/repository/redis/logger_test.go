package redis

import (
	"context"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestZapLogging(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	logging := zapLogging{log: zap.New(core).With(zap.String("component", "go-redis"))}

	// Bentuk pesan seperti yang ditulis go-redis: format printf dengan baris baru di akhir.
	logging.Printf(context.Background(), "redis: connection pool: failed to dial after %d attempts: %v\n", 5, "dial tcp: refused")

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("got %d log lines, want 1", len(entries))
	}
	got := entries[0]
	want := "redis: connection pool: failed to dial after 5 attempts: dial tcp: refused"
	if got.Level != zapcore.WarnLevel || got.Message != want || got.ContextMap()["component"] != "go-redis" {
		t.Errorf("entry = %v %q %v, want warn %q with component go-redis", got.Level, got.Message, got.ContextMap(), want)
	}
}
