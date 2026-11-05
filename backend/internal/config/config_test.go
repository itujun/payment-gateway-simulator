package config

import "testing"

func TestLoad(t *testing.T) {
	tests := []struct {
		name     string
		appEnv   string
		port     string
		wantEnv  string
		wantPort int
		wantErr  bool
	}{
		{name: "defaults", wantEnv: EnvDevelopment, wantPort: defaultPort},
		{name: "explicit values", appEnv: EnvProduction, port: "9000", wantEnv: EnvProduction, wantPort: 9000},
		{name: "unknown env", appEnv: "staging", wantErr: true},
		{name: "non-numeric port", port: "abc", wantErr: true},
		{name: "port out of range", port: "70000", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tt.appEnv)
			t.Setenv("PORT", tt.port)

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
		})
	}
}
