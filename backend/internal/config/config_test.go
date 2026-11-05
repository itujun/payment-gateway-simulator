package config

import "testing"

const (
	testDatabaseURL = "postgres://user:pass@localhost:5432/db"
	testRedisURL    = "redis://localhost:6379/0"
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
