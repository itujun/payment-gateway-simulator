package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

func TestAdminRegistrar_StoresNormalizedEmailAndHashedPassword(t *testing.T) {
	users, hasher := &fakeUserRepository{}, &fakeHasher{}

	admin, err := NewAdminRegistrar(users, hasher).Register(context.Background(), "  Admin@PayWaySim.ID ", "rahasia123")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	if users.calls != 1 || users.email != "admin@paywaysim.id" {
		t.Errorf("repository calls = %d, email = %q, want 1 call with normalized email", users.calls, users.email)
	}
	if users.passwordHash != "hashed:rahasia123" {
		t.Errorf("stored password = %q, want the hashed value", users.passwordHash)
	}
	if admin.Role != domain.RoleAdmin {
		t.Errorf("role = %q, want %q", admin.Role, domain.RoleAdmin)
	}
}

// Aturan email dan password sama dengan register biasa (validateAccount, diuji lengkap di
// TestRegister_RejectsInvalidInput); di sini cukup dibuktikan bahwa aturan itu ikut dipakai.
func TestAdminRegistrar_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name     string
		email    string
		password string
		wantErr  error
	}{
		{name: "invalid email", email: "admin", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "weak password", email: "admin@paywaysim.id", password: "rahasiaku", wantErr: ErrInvalidPassword},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			users, hasher := &fakeUserRepository{}, &fakeHasher{}

			_, err := NewAdminRegistrar(users, hasher).Register(context.Background(), tt.email, tt.password)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if users.calls != 0 || hasher.hashCalls != 0 {
				t.Errorf("repository calls = %d, hash calls = %d, want none for invalid input", users.calls, hasher.hashCalls)
			}
		})
	}
}

func TestAdminRegistrar_ReturnsRepositoryError(t *testing.T) {
	users := &fakeUserRepository{err: domain.ErrEmailAlreadyExists}

	_, err := NewAdminRegistrar(users, &fakeHasher{}).Register(context.Background(), "admin@paywaysim.id", "rahasia123")
	if !errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("err = %v, want ErrEmailAlreadyExists", err)
	}
}
