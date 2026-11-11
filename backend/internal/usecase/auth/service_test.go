package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// fakeUserRepository mencatat argumen yang diterima dan mengembalikan err yang disiapkan.
type fakeUserRepository struct {
	calls        int
	email        string
	passwordHash string
	err          error
}

func (f *fakeUserRepository) CreateUserWithWallet(_ context.Context, email, passwordHash string) (domain.User, error) {
	f.calls++
	f.email, f.passwordHash = email, passwordHash
	if f.err != nil {
		return domain.User{}, f.err
	}
	return domain.User{ID: uuid.New(), Email: email, PasswordHash: passwordHash, Role: domain.RoleUser}, nil
}

func fakeHash(password string) string { return "hashed:" + password }

func TestRegister_StoresNormalizedEmailAndHashedPassword(t *testing.T) {
	repo := &fakeUserRepository{}
	service := NewService(repo, fakeHash)

	user, err := service.Register(context.Background(), "  Juna@Example.COM ", "rahasia123")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	if repo.email != "juna@example.com" {
		t.Errorf("stored email = %q, want normalized %q", repo.email, "juna@example.com")
	}
	if repo.passwordHash != "hashed:rahasia123" {
		t.Errorf("stored password = %q, want the hashed value", repo.passwordHash)
	}
	if user.Role != domain.RoleUser {
		t.Errorf("role = %q, want %q", user.Role, domain.RoleUser)
	}
}

func TestRegister_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name     string
		email    string
		password string
		wantErr  error
	}{
		{name: "empty email", email: "", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email without at sign", email: "juna.example.com", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email without domain", email: "juna@", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email with display name", email: "Juna <juna@example.com>", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email with inner space", email: "ju na@example.com", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email too long", email: strings.Repeat("a", 243) + "@example.com", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "empty password", email: "juna@example.com", password: "", wantErr: ErrInvalidPassword},
		{name: "password too short", email: "juna@example.com", password: "rahas12", wantErr: ErrInvalidPassword},
		{name: "password too long", email: "juna@example.com", password: strings.Repeat("a1", 64) + "x", wantErr: ErrInvalidPassword},
		{name: "password without digit", email: "juna@example.com", password: "rahasiaku", wantErr: ErrInvalidPassword},
		{name: "password without letter", email: "juna@example.com", password: "12345678", wantErr: ErrInvalidPassword},
		{name: "password of only symbols and digits", email: "juna@example.com", password: "!@#$1234", wantErr: ErrInvalidPassword},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeUserRepository{}
			hashed := false
			service := NewService(repo, func(p string) string { hashed = true; return p })

			_, err := service.Register(context.Background(), tt.email, tt.password)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if repo.calls != 0 {
				t.Error("repository was called for invalid input")
			}
			if hashed {
				t.Error("password was hashed for invalid input")
			}
		})
	}
}

func TestRegister_AcceptsBoundaryPasswords(t *testing.T) {
	tests := []struct {
		name     string
		password string
	}{
		{name: "exactly 8 characters", password: "rahasi12"},
		{name: "exactly 128 characters", password: strings.Repeat("a1", 64)},
		// Panjang dihitung per karakter, bukan byte: 128 karakter ini berukuran 192 byte.
		{name: "128 characters with multi-byte letters", password: strings.Repeat("é1", 64)},
		{name: "spaces allowed", password: "kata sandi 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewService(&fakeUserRepository{}, fakeHash)
			if _, err := service.Register(context.Background(), "juna@example.com", tt.password); err != nil {
				t.Errorf("Register: %v", err)
			}
		})
	}
}

func TestRegister_ReturnsRepositoryError(t *testing.T) {
	service := NewService(&fakeUserRepository{err: domain.ErrEmailAlreadyExists}, fakeHash)

	_, err := service.Register(context.Background(), "juna@example.com", "rahasia123")
	if !errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("err = %v, want ErrEmailAlreadyExists", err)
	}
}
