package config

import (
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
)

// Config adalah seluruh konfigurasi aplikasi yang sudah tervalidasi.
type Config struct {
	Env         string
	Port        int
	DatabaseURL string
	RedisURL    string
}

// Load membaca environment variable dan mengembalikan semua pelanggaran sekaligus,
// supaya aplikasi gagal saat startup, bukan di tengah request.
func Load() (*Config, error) {
	env, envErr := parseEnv(os.Getenv("APP_ENV"))
	port, portErr := parsePort(os.Getenv("PORT"))
	databaseURL, databaseErr := requireEnv("DATABASE_URL")
	redisURL, redisErr := requireEnv("REDIS_URL")
	if err := errors.Join(envErr, portErr, databaseErr, redisErr); err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	return &Config{
		Env:         env,
		Port:        port,
		DatabaseURL: databaseURL,
		RedisURL:    redisURL,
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
