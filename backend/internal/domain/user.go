package domain

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Role menentukan hak akses akun. Nilainya sama dengan CHECK di kolom users.role.
type Role string

const (
	RoleUser     Role = "user"
	RoleMerchant Role = "merchant"
	RoleAdmin    Role = "admin"
)

// Valid melaporkan apakah r salah satu role yang dikenal.
func (r Role) Valid() bool {
	switch r {
	case RoleUser, RoleMerchant, RoleAdmin:
		return true
	}
	return false
}

// User adalah akun login dashboard (email + password).
// Struct ini tidak punya tag JSON: handler memakai DTO sendiri,
// jadi PasswordHash tidak mungkin ikut terkirim ke client.
type User struct {
	ID           uuid.UUID
	Email        string
	PasswordHash string
	Role         Role
	IsActive     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// NormalizeEmail membuang spasi di tepi dan mengubah email ke huruf kecil,
// supaya "A@x.id" dan "a@x.id" dianggap akun yang sama.
// Panggil sebelum menyimpan maupun mencari email.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// UserRepository menyimpan akun. Implementasinya ada di repository/postgres.
type UserRepository interface {
	// CreateUserWithWallet membuat user ber-role user beserta wallet-nya secara atomik:
	// keduanya tersimpan, atau tidak sama sekali.
	// Mengembalikan ErrEmailAlreadyExists bila email sudah terdaftar.
	CreateUserWithWallet(ctx context.Context, email, passwordHash string) (User, error)

	// CreateUserWithMerchant membuat user ber-role merchant beserta profil merchant-nya secara atomik.
	// Dari merchant hanya BusinessName, APIKeyHash, APIKeyPrefix, dan WebhookSecretEncrypted yang dipakai;
	// field lain diisi database. Mengembalikan ErrEmailAlreadyExists bila email sudah terdaftar.
	CreateUserWithMerchant(ctx context.Context, email, passwordHash string, merchant Merchant) (User, Merchant, error)

	// CreateAdmin membuat user ber-role admin. Admin tidak punya wallet maupun profil merchant.
	// Mengembalikan ErrEmailAlreadyExists bila email sudah terdaftar.
	CreateAdmin(ctx context.Context, email, passwordHash string) (User, error)

	// GetUserByEmail mencari akun berdasarkan email yang sudah dinormalisasi.
	// Mengembalikan ErrUserNotFound bila email belum terdaftar.
	GetUserByEmail(ctx context.Context, email string) (User, error)

	// GetUserByID mencari akun berdasarkan ID. Mengembalikan ErrUserNotFound bila tidak ada.
	GetUserByID(ctx context.Context, id uuid.UUID) (User, error)
}
