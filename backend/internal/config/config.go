package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
)

// Nilai yang valid untuk APP_ENV.
const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

const (
	defaultPort = 8080
	maxPort     = 65535
	// Panjang kunci rahasia dalam byte: AES-256 untuk webhook secret, HMAC-SHA256 untuk JWT.
	secretKeySize = 32
)

// Config adalah seluruh konfigurasi aplikasi yang sudah tervalidasi.
type Config struct {
	Env         string
	Port        int
	DatabaseURL string
	RedisURL    string
	// WebhookSecretKey mengenkripsi webhook secret merchant di database.
	WebhookSecretKey []byte
	// JWTSecret menandatangani access token login dashboard.
	JWTSecret []byte
}

// Load membaca environment variable dan mengembalikan semua pelanggaran sekaligus,
// supaya aplikasi gagal saat startup, bukan di tengah request.
func Load() (*Config, error) {
	env, envErr := parseEnv(os.Getenv("APP_ENV"))
	port, portErr := parsePort(os.Getenv("PORT"))
	databaseURL, databaseErr := requireEnv("DATABASE_URL")
	redisURL, redisErr := requireEnv("REDIS_URL")
	webhookSecretKey, webhookSecretKeyErr := parseSecretKey("WEBHOOK_SECRET_ENCRYPTION_KEY")
	jwtSecret, jwtSecretErr := parseSecretKey("JWT_SECRET")
	keyReuseErr := requireDistinctKeys(jwtSecret, webhookSecretKey)
	if err := errors.Join(envErr, portErr, databaseErr, redisErr, webhookSecretKeyErr, jwtSecretErr, keyReuseErr); err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	return &Config{
		Env:              env,
		Port:             port,
		DatabaseURL:      databaseURL,
		RedisURL:         redisURL,
		WebhookSecretKey: webhookSecretKey,
		JWTSecret:        jwtSecret,
	}, nil
}

// IsProduction melaporkan apakah aplikasi berjalan di production.
func (c *Config) IsProduction() bool {
	return c.Env == EnvProduction
}

func requireEnv(name string) (string, error) {
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	return value, nil
}

func parseEnv(raw string) (string, error) {
	switch raw {
	case "":
		return EnvDevelopment, nil
	case EnvDevelopment, EnvProduction:
		return raw, nil
	default:
		return "", fmt.Errorf("APP_ENV must be %q or %q, got %q", EnvDevelopment, EnvProduction, raw)
	}
}

func parsePort(raw string) (int, error) {
	if raw == "" {
		return defaultPort, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > maxPort {
		return 0, fmt.Errorf("PORT must be a number between 1 and %d, got %q", maxPort, raw)
	}
	return port, nil
}

// parseSecretKey membaca kunci rahasia 32 byte dalam base64, dibuat dengan: openssl rand -base64 32.
// Nilai env tidak pernah ikut pesan error, karena isinya rahasia.
func parseSecretKey(name string) ([]byte, error) {
	raw, err := requireEnv(name)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != secretKeySize {
		return nil, fmt.Errorf("%s must be base64 of exactly %d bytes (generate with: openssl rand -base64 %d)", name, secretKeySize, secretKeySize)
	}
	return key, nil
}

// requireDistinctKeys menolak satu kunci yang dipakai untuk dua tugas: bila kunci itu bocor,
// penyerang langsung bisa memalsukan login sekaligus membuka webhook secret semua merchant.
func requireDistinctKeys(jwtSecret, webhookSecretKey []byte) error {
	// Kunci kosong sudah dilaporkan parseSecretKey; bytes.Equal(nil, nil) juga bernilai true.
	if jwtSecret != nil && bytes.Equal(jwtSecret, webhookSecretKey) {
		return errors.New("JWT_SECRET and WEBHOOK_SECRET_ENCRYPTION_KEY must be different keys")
	}
	return nil
}
