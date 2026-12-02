package auth

import (
	"context"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// AdminRegistrar membuat akun admin. Sengaja tidak ada route HTTP-nya: akun operator hanya dibuat
// oleh orang yang punya akses ke server, lewat cmd/admin. Dipisah dari Service karena hanya butuh
// repository dan hasher, tanpa token maupun kredensial merchant.
type AdminRegistrar struct {
	users     domain.UserRepository
	passwords PasswordHasher
}

// NewAdminRegistrar membuat AdminRegistrar. Di production, passwords diisi password.Hasher.
func NewAdminRegistrar(users domain.UserRepository, passwords PasswordHasher) *AdminRegistrar {
	return &AdminRegistrar{users: users, passwords: passwords}
}

// Register membuat akun admin dengan aturan email dan password yang sama dengan register biasa.
// Mengembalikan ErrInvalidEmail, ErrInvalidPassword, atau domain.ErrEmailAlreadyExists.
func (r *AdminRegistrar) Register(ctx context.Context, email, password string) (domain.User, error) {
	email, err := validateAccount(email, password)
	if err != nil {
		return domain.User{}, err
	}
	return r.users.CreateAdmin(ctx, email, r.passwords.Hash(password))
}
