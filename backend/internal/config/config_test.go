package config

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

const (
	testDatabaseURL = "postgres://user:pass@localhost:5432/db"
	testRedisURL    = "redis://localhost:6379/0"
	// base64 dari "0123456789abcdef0123456789abcdef" (32 byte).
	testWebhookSecretKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	// base64 dari "abcdef0123456789abcdef0123456789" (32 byte).
	testJWTSecret = "YWJjZGVmMDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODk="
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name        string
		appEnv      string
		port        string
		databaseURL string
		redisURL    string
		wantEnv     string
		wantPort    int
		wantErr     bool
	}{
		{name: "defaults", databaseURL: testDatabaseURL, redisURL: testRedisURL, wantEnv: EnvDevelopment, wantPort: defaultPort},
		{name: "explicit values", appEnv: EnvProduction, port: "9000", databaseURL: testDatabaseURL, redisURL: testRedisURL, wantEnv: EnvProduction, wantPort: 9000},
		{name: "unknown env", appEnv: "staging", databaseURL: testDatabaseURL, redisURL: testRedisURL, wantErr: true},
		{name: "non-numeric port", port: "abc", databaseURL: testDatabaseURL, redisURL: testRedisURL, wantErr: true},
		{name: "port out of range", port: "70000", databaseURL: testDatabaseURL, redisURL: testRedisURL, wantErr: true},
		{name: "missing database url", redisURL: testRedisURL, wantErr: true},
		{name: "missing redis url", databaseURL: testDatabaseURL, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tt.appEnv)
			t.Setenv("PORT", tt.port)
			t.Setenv("DATABASE_URL", tt.databaseURL)
			t.Setenv("REDIS_URL", tt.redisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
			t.Setenv("JWT_SECRET", testJWTSecret)

			cfg, err := Load()

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.Env != tt.wantEnv || cfg.Port != tt.wantPort {
				t.Errorf("got env=%q port=%d, want env=%q port=%d", cfg.Env, cfg.Port, tt.wantEnv, tt.wantPort)
			}
			if cfg.DatabaseURL != tt.databaseURL || cfg.RedisURL != tt.redisURL {
				t.Errorf("got database=%q redis=%q, want database=%q redis=%q", cfg.DatabaseURL, cfg.RedisURL, tt.databaseURL, tt.redisURL)
			}
		})
	}
}

func TestLoadWebhookSecretKey(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		want    []byte
		wantErr bool
	}{
		{name: "valid", key: testWebhookSecretKey, want: []byte("0123456789abcdef0123456789abcdef")},
		{name: "missing", key: "", wantErr: true},
		{name: "not base64", key: "not-base64-at-all!", wantErr: true},
		// base64 dari "short-key" (9 byte).
		{name: "too short", key: "c2hvcnQta2V5", wantErr: true},
		// base64 dari 33 byte: kelebihan satu byte pun ditolak.
		{name: "too long", key: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWYw", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", testDatabaseURL)
			t.Setenv("REDIS_URL", testRedisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", tt.key)
			t.Setenv("JWT_SECRET", testJWTSecret)

			cfg, err := Load()

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				// Kunci yang salah format pun tetap rahasia, jadi tidak boleh tercetak di log startup.
				if tt.key != "" && strings.Contains(err.Error(), tt.key) {
					t.Errorf("error message leaks the key value: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !bytes.Equal(cfg.WebhookSecretKey, tt.want) {
				t.Errorf("WebhookSecretKey = %q, want %q", cfg.WebhookSecretKey, tt.want)
			}
		})
	}
}

func TestLoadJWTSecret(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		want    []byte
		wantErr bool
	}{
		{name: "valid", key: testJWTSecret, want: []byte("abcdef0123456789abcdef0123456789")},
		{name: "missing", key: "", wantErr: true},
		// base64 dari "short-key" (9 byte).
		{name: "too short", key: "c2hvcnQta2V5", wantErr: true},
		// Satu kunci untuk dua tugas: bocor sekali, dua sistem jebol.
		{name: "same as webhook key", key: testWebhookSecretKey, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", testDatabaseURL)
			t.Setenv("REDIS_URL", testRedisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
			t.Setenv("JWT_SECRET", tt.key)

			cfg, err := Load()

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if tt.key != "" && strings.Contains(err.Error(), tt.key) {
					t.Errorf("error message leaks the key value: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !bytes.Equal(cfg.JWTSecret, tt.want) {
				t.Errorf("JWTSecret = %q, want %q", cfg.JWTSecret, tt.want)
			}
		})
	}
}

func TestLoadTrustedProxies(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{name: "unset trusts no proxy", raw: "", want: nil},
		{name: "only spaces", raw: "  ", want: nil},
		{name: "single ip", raw: "10.0.0.5", want: []string{"10.0.0.5"}},
		{name: "list with spaces", raw: "172.18.0.0/16, 10.0.0.5 ,::1", want: []string{"172.18.0.0/16", "10.0.0.5", "::1"}},
		{name: "not an ip", raw: "caddy", wantErr: true},
		{name: "empty entry", raw: "10.0.0.5,,10.0.0.6", wantErr: true},
		{name: "bad prefix length", raw: "10.0.0.0/33", wantErr: true},
		{name: "trust all ipv4", raw: "0.0.0.0/0", wantErr: true},
		{name: "trust all ipv6", raw: "::/0", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", testDatabaseURL)
			t.Setenv("REDIS_URL", testRedisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
			t.Setenv("JWT_SECRET", testJWTSecret)
			t.Setenv("TRUSTED_PROXIES", tt.raw)

			cfg, err := Load()

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(cfg.TrustedProxies, tt.want) {
				t.Errorf("TrustedProxies = %q, want %q", cfg.TrustedProxies, tt.want)
			}
		})
	}
}

// TestLoadFlags menguji semua env bernilai "true"/"false" dengan kasus yang sama.
func TestLoadFlags(t *testing.T) {
	flags := map[string]func(*Config) bool{
		"ENABLE_API_DOCS":        func(c *Config) bool { return c.EnableAPIDocs },
		"ENABLE_SIMULATED_TOPUP": func(c *Config) bool { return c.EnableSimulatedTopup },
	}
	tests := []struct {
		name    string
		raw     string
		want    bool
		wantErr bool
	}{
		{name: "unset is off", raw: "", want: false},
		{name: "true", raw: "true", want: true},
		{name: "false", raw: "false", want: false},
		// Nilai yang diterima strconv.ParseBool tetap ditolak: hanya "true" atau "false".
		{name: "one", raw: "1", wantErr: true},
		{name: "upper case", raw: "TRUE", wantErr: true},
		{name: "typo", raw: "ture", wantErr: true},
	}

	for flag, value := range flags {
		for _, tt := range tests {
			t.Run(flag+"/"+tt.name, func(t *testing.T) {
				t.Setenv("DATABASE_URL", testDatabaseURL)
				t.Setenv("REDIS_URL", testRedisURL)
				t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
				t.Setenv("JWT_SECRET", testJWTSecret)
				// Semua flag dikosongkan dulu, supaya env di terminal tidak ikut menentukan hasil.
				for other := range flags {
					t.Setenv(other, "")
				}
				t.Setenv(flag, tt.raw)

				cfg, err := Load()

				if tt.wantErr {
					if err == nil {
						t.Fatal("expected an error, got nil")
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got := value(cfg); got != tt.want {
					t.Errorf("%s = %v, want %v", flag, got, tt.want)
				}
				// Flag lain tidak ikut menyala.
				for other, otherValue := range flags {
					if other != flag && otherValue(cfg) {
						t.Errorf("%s turned on by %s=%q", other, flag, tt.raw)
					}
				}
			})
		}
	}
}
