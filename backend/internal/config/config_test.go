package config

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	testDatabaseURL = "postgres://user:pass@localhost:5432/db"
	testRedisURL    = "redis://localhost:6379/0"
	// base64 dari "0123456789abcdef0123456789abcdef" (32 byte).
	testWebhookSecretKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	// base64 dari "abcdef0123456789abcdef0123456789" (32 byte).
	testJWTSecret = "YWJjZGVmMDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODk="
	// Bentuk key sandbox Midtrans, bukan key asli.
	testMidtransServerKey = "SB-Mid-server-TestOnlyNotARealKey123"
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
			// Production mewajibkan server key; TestLoadMidtrans menguji aturan itu sendiri.
			t.Setenv("MIDTRANS_SERVER_KEY", testMidtransServerKey)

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

// LoadDatabaseURL tidak boleh ikut mewajibkan variable lain: cmd/admin cukup butuh database.
func TestLoadDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", testDatabaseURL)
	t.Setenv("REDIS_URL", "")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("APP_ENV", "staging")

	got, err := LoadDatabaseURL()
	if err != nil || got != testDatabaseURL {
		t.Errorf("LoadDatabaseURL() = %q, %v, want %q", got, err, testDatabaseURL)
	}

	t.Setenv("DATABASE_URL", "")
	if _, err := LoadDatabaseURL(); err == nil || !strings.Contains(err.Error(), "DATABASE_URL is required") {
		t.Errorf("empty DATABASE_URL: err = %v, want DATABASE_URL is required", err)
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

func TestLoadPublicAppURL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "unset means no checkout url", raw: "", want: ""},
		{name: "https origin", raw: "https://paywaysim.example", want: "https://paywaysim.example"},
		{name: "trailing slash removed", raw: "https://paywaysim.example/", want: "https://paywaysim.example"},
		{name: "local vite dev server", raw: "http://localhost:5173", want: "http://localhost:5173"},
		{name: "with path", raw: "https://paywaysim.example/app", wantErr: true},
		{name: "with query", raw: "https://paywaysim.example?x=1", wantErr: true},
		{name: "with fragment", raw: "https://paywaysim.example#pay", wantErr: true},
		{name: "with userinfo", raw: "https://user:pass@paywaysim.example", wantErr: true},
		{name: "without scheme", raw: "paywaysim.example", wantErr: true},
		{name: "other scheme", raw: "ftp://paywaysim.example", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", testDatabaseURL)
			t.Setenv("REDIS_URL", testRedisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
			t.Setenv("JWT_SECRET", testJWTSecret)
			t.Setenv("PUBLIC_APP_URL", tt.raw)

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
			if cfg.PublicAppURL != tt.want {
				t.Errorf("PublicAppURL = %q, want %q", cfg.PublicAppURL, tt.want)
			}
		})
	}
}

// TestLoadFlags menguji semua env bernilai "true"/"false" dengan kasus yang sama.
func TestLoadFlags(t *testing.T) {
	flags := map[string]func(*Config) bool{
		"ENABLE_API_DOCS":               func(c *Config) bool { return c.EnableAPIDocs },
		"ENABLE_SIMULATED_TOPUP":        func(c *Config) bool { return c.EnableSimulatedTopup },
		"WEBHOOK_ALLOW_PRIVATE_TARGETS": func(c *Config) bool { return c.Webhook.AllowPrivateTargets },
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

// TestLoadWebhookProduction melengkapi TestLoadFlags (yang berjalan di development): di production
// perlindungan SSRF tidak boleh dimatikan.
func TestLoadWebhookProduction(t *testing.T) {
	tests := []struct {
		raw     string
		wantErr bool
	}{
		{raw: "", wantErr: false},
		{raw: "false", wantErr: false},
		{raw: "true", wantErr: true},
	}
	for _, tt := range tests {
		t.Run("allow private "+tt.raw, func(t *testing.T) {
			t.Setenv("APP_ENV", EnvProduction)
			t.Setenv("DATABASE_URL", testDatabaseURL)
			t.Setenv("REDIS_URL", testRedisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
			t.Setenv("JWT_SECRET", testJWTSecret)
			t.Setenv("MIDTRANS_SERVER_KEY", testMidtransServerKey)
			t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", tt.raw)

			cfg, err := Load()

			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "WEBHOOK_ALLOW_PRIVATE_TARGETS") {
					t.Fatalf("err = %v, want an error naming WEBHOOK_ALLOW_PRIVATE_TARGETS", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.Webhook.AllowPrivateTargets {
				t.Error("AllowPrivateTargets = true in production")
			}
		})
	}
}

func TestLoadMidtrans(t *testing.T) {
	// env adalah semua MIDTRANS_* plus APP_ENV; yang tidak diisi dikosongkan.
	type env struct {
		appEnv, serverKey, midtransEnv, notificationURL, finishURL, timeout string
	}
	tests := []struct {
		name    string
		env     env
		want    Midtrans
		wantErr string // potongan pesan error; kosong berarti harus berhasil
	}{
		{
			name: "unset in development disables midtrans",
			env:  env{},
			want: Midtrans{Timeout: defaultMidtransTimeout},
		},
		{
			name: "all values",
			env: env{
				serverKey: testMidtransServerKey, midtransEnv: "sandbox",
				notificationURL: "https://example.ngrok-free.dev/api/v1/webhooks/midtrans",
				finishURL:       "http://localhost:5173/user/topups/finish", timeout: "500ms",
			},
			want: Midtrans{
				ServerKey:       testMidtransServerKey,
				NotificationURL: "https://example.ngrok-free.dev/api/v1/webhooks/midtrans",
				FinishURL:       "http://localhost:5173/user/topups/finish",
				Timeout:         500 * time.Millisecond,
			},
		},
		{
			name: "production environment",
			env:  env{serverKey: "Mid-server-live", midtransEnv: "production"},
			want: Midtrans{ServerKey: "Mid-server-live", Production: true, Timeout: defaultMidtransTimeout},
		},
		{
			name: "timeout at maximum",
			env:  env{timeout: "15s"},
			want: Midtrans{Timeout: 15 * time.Second},
		},
		// PayWaySim di VPS tetap memakai Midtrans Sandbox, jadi APP_ENV=production + sandbox sah.
		{
			name: "app production with sandbox key",
			env:  env{appEnv: "production", serverKey: testMidtransServerKey},
			want: Midtrans{ServerKey: testMidtransServerKey, Timeout: defaultMidtransTimeout},
		},
		{name: "app production without key", env: env{appEnv: "production"}, wantErr: "MIDTRANS_SERVER_KEY is required"},
		{name: "unknown midtrans env", env: env{midtransEnv: "live"}, wantErr: "MIDTRANS_ENV must be"},
		{name: "sandbox key on midtrans production", env: env{serverKey: testMidtransServerKey, midtransEnv: "production"}, wantErr: "sandbox key"},
		{name: "notification url over http", env: env{notificationURL: "http://example.com/hook"}, wantErr: "MIDTRANS_NOTIFICATION_URL"},
		{name: "relative notification url", env: env{notificationURL: "/api/v1/webhooks/midtrans"}, wantErr: "MIDTRANS_NOTIFICATION_URL"},
		{name: "notification url without host", env: env{notificationURL: "https:///api/v1/webhooks/midtrans"}, wantErr: "MIDTRANS_NOTIFICATION_URL"},
		{name: "finish url without scheme", env: env{finishURL: "localhost:5173/finish"}, wantErr: "MIDTRANS_FINISH_URL"},
		{name: "finish url other scheme", env: env{finishURL: "ftp://example.com/finish"}, wantErr: "MIDTRANS_FINISH_URL"},
		{name: "timeout without unit", env: env{timeout: "8"}, wantErr: "MIDTRANS_TIMEOUT"},
		{name: "zero timeout", env: env{timeout: "0s"}, wantErr: "MIDTRANS_TIMEOUT"},
		{name: "timeout above maximum", env: env{timeout: "16s"}, wantErr: "MIDTRANS_TIMEOUT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", testDatabaseURL)
			t.Setenv("REDIS_URL", testRedisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
			t.Setenv("JWT_SECRET", testJWTSecret)
			t.Setenv("APP_ENV", tt.env.appEnv)
			t.Setenv("MIDTRANS_SERVER_KEY", tt.env.serverKey)
			t.Setenv("MIDTRANS_ENV", tt.env.midtransEnv)
			t.Setenv("MIDTRANS_NOTIFICATION_URL", tt.env.notificationURL)
			t.Setenv("MIDTRANS_FINISH_URL", tt.env.finishURL)
			t.Setenv("MIDTRANS_TIMEOUT", tt.env.timeout)

			cfg, err := Load()

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want an error containing %q", err, tt.wantErr)
				}
				// Server key rahasia, jadi tidak boleh tercetak di log startup.
				if tt.env.serverKey != "" && strings.Contains(err.Error(), tt.env.serverKey) {
					t.Errorf("error message leaks the server key: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.Midtrans != tt.want {
				t.Errorf("Midtrans = %+v, want %+v", cfg.Midtrans, tt.want)
			}
			if got, want := cfg.Midtrans.Enabled(), tt.want.ServerKey != ""; got != want {
				t.Errorf("Enabled() = %v, want %v", got, want)
			}
		})
	}
}

func TestLoadPaymentExpiry(t *testing.T) {
	tests := []struct {
		name      string
		interval  string
		batchSize string
		want      PaymentExpiry
		wantErr   bool
	}{
		{name: "defaults", want: PaymentExpiry{Interval: time.Minute, BatchSize: 500}},
		{name: "explicit values", interval: "30s", batchSize: "100", want: PaymentExpiry{Interval: 30 * time.Second, BatchSize: 100}},
		{name: "smallest values", interval: "1s", batchSize: "1", want: PaymentExpiry{Interval: time.Second, BatchSize: 1}},
		{name: "largest values", interval: "1h", batchSize: "10000", want: PaymentExpiry{Interval: time.Hour, BatchSize: 10000}},
		{name: "interval without unit", interval: "60", wantErr: true},
		{name: "interval too short", interval: "999ms", wantErr: true},
		{name: "interval too long", interval: "61m", wantErr: true},
		{name: "zero interval", interval: "0s", wantErr: true},
		{name: "zero batch", batchSize: "0", wantErr: true},
		{name: "negative batch", batchSize: "-5", wantErr: true},
		{name: "batch too large", batchSize: "10001", wantErr: true},
		{name: "batch not a number", batchSize: "500x", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", testDatabaseURL)
			t.Setenv("REDIS_URL", testRedisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
			t.Setenv("JWT_SECRET", testJWTSecret)
			t.Setenv("PAYMENT_EXPIRY_INTERVAL", tt.interval)
			t.Setenv("PAYMENT_EXPIRY_BATCH_SIZE", tt.batchSize)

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
			if cfg.PaymentExpiry != tt.want {
				t.Errorf("PaymentExpiry = %+v, want %+v", cfg.PaymentExpiry, tt.want)
			}
		})
	}
}

func TestLoadWebhookDelivery(t *testing.T) {
	defaults := Webhook{Timeout: 10 * time.Second, Workers: 5, PollInterval: 5 * time.Second, MaxAttempts: 5, RetryBase: 30 * time.Second}
	tests := []struct {
		name, timeout, workers, interval, attempts, base string
		want                                             Webhook
		wantErr                                          bool
	}{
		{name: "defaults", want: defaults},
		{name: "explicit values", timeout: "3s", workers: "2", interval: "1m", attempts: "3", base: "2s",
			want: Webhook{Timeout: 3 * time.Second, Workers: 2, PollInterval: time.Minute, MaxAttempts: 3, RetryBase: 2 * time.Second}},
		{name: "smallest values", timeout: "1s", workers: "1", interval: "1s", attempts: "1", base: "1s",
			want: Webhook{Timeout: time.Second, Workers: 1, PollInterval: time.Second, MaxAttempts: 1, RetryBase: time.Second}},
		{name: "largest values", timeout: "30s", workers: "50", interval: "60s", attempts: "20", base: "60m",
			want: Webhook{Timeout: 30 * time.Second, Workers: 50, PollInterval: time.Minute, MaxAttempts: 20, RetryBase: time.Hour}},
		{name: "timeout too short", timeout: "500ms", wantErr: true},
		{name: "timeout too long", timeout: "31s", wantErr: true},
		{name: "timeout without unit", timeout: "10", wantErr: true},
		{name: "zero workers", workers: "0", wantErr: true},
		{name: "too many workers", workers: "51", wantErr: true},
		{name: "workers not a number", workers: "five", wantErr: true},
		{name: "interval too short", interval: "999ms", wantErr: true},
		{name: "interval too long", interval: "61s", wantErr: true},
		{name: "zero attempts", attempts: "0", wantErr: true},
		{name: "too many attempts", attempts: "21", wantErr: true},
		{name: "attempts not a number", attempts: "five", wantErr: true},
		{name: "retry base too short", base: "999ms", wantErr: true},
		{name: "retry base too long", base: "61m", wantErr: true},
		{name: "retry base without unit", base: "30", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", testDatabaseURL)
			t.Setenv("REDIS_URL", testRedisURL)
			t.Setenv("WEBHOOK_SECRET_ENCRYPTION_KEY", testWebhookSecretKey)
			t.Setenv("JWT_SECRET", testJWTSecret)
			t.Setenv("WEBHOOK_TIMEOUT", tt.timeout)
			t.Setenv("WEBHOOK_WORKERS", tt.workers)
			t.Setenv("WEBHOOK_POLL_INTERVAL", tt.interval)
			t.Setenv("WEBHOOK_MAX_ATTEMPTS", tt.attempts)
			t.Setenv("WEBHOOK_RETRY_BASE", tt.base)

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
			if cfg.Webhook != tt.want {
				t.Errorf("Webhook = %+v, want %+v", cfg.Webhook, tt.want)
			}
			// Lease selalu lebih panjang dari timeout, apa pun nilainya.
			if lease := cfg.Webhook.Lease(); lease != tt.want.Timeout+15*time.Second {
				t.Errorf("Lease() = %s, want timeout + 15s", lease)
			}
		})
	}
}
