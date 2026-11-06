package logger

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestNewConfig(t *testing.T) {
	tests := []struct {
		name         string
		isProduction bool
		wantEncoding string
		wantLevel    zapcore.Level
	}{
		{name: "development", wantEncoding: "console", wantLevel: zapcore.DebugLevel},
		{name: "production", isProduction: true, wantEncoding: "json", wantLevel: zapcore.InfoLevel},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newConfig(tt.isProduction)

			if cfg.Encoding != tt.wantEncoding {
				t.Errorf("encoding = %q, want %q", cfg.Encoding, tt.wantEncoding)
			}
			if got := cfg.Level.Level(); got != tt.wantLevel {
				t.Errorf("level = %v, want %v", got, tt.wantLevel)
			}
			if cfg.Sampling != nil {
				t.Error("sampling must stay off so no log line is dropped")
			}
		})
	}
}

func TestEncodeTimeUTC(t *testing.T) {
	wib := time.FixedZone("WIB", 7*60*60)
	entry := zapcore.Entry{Time: time.Date(2026, 11, 6, 9, 0, 0, 0, wib)}

	encoder := zapcore.NewJSONEncoder(newConfig(true).EncoderConfig)
	buffer, err := encoder.EncodeEntry(entry, nil)
	if err != nil {
		t.Fatalf("EncodeEntry: %v", err)
	}

	if want := `"2026-11-06T02:00:00Z"`; !strings.Contains(buffer.String(), want) {
		t.Errorf("log = %s, want time %s", buffer.String(), want)
	}
}

func TestFromContext(t *testing.T) {
	stored := zap.NewExample()

	if got := FromContext(WithContext(context.Background(), stored)); got != stored {
		t.Error("expected the logger stored in the context")
	}
	if FromContext(context.Background()) == nil {
		t.Error("expected a usable logger when the context has none")
	}
}
