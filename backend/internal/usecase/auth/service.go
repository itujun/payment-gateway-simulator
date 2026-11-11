// Package auth berisi logika bisnis registrasi dan autentikasi akun.
package auth

import (
	"context"
	"errors"
	"net/mail"
	"unicode"
	"unicode/utf8"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

const (
	minPasswordLength = 8
	// Batas atas mencegah input raksasa membebani hashing Argon2id.
	maxPasswordLength = 128
	// Panjang maksimum alamat email yang bisa dipakai mengirim email (RFC 5321).
	maxEmailLength = 254
)

// Error validasi input. Handler memetakannya ke 400.
var (
	ErrInvalidEmail    = errors.New("auth: invalid email")
	ErrInvalidPassword = errors.New("auth: invalid password")
)

// Service menjalankan alur registrasi dan autentikasi.
type Service struct {
	users domain.UserRepository
	// hashPassword berupa fungsi supaya test tidak perlu menjalankan Argon2id yang lambat.
	hashPassword func(password string) string
}

// NewService membuat Service. Di production, hashPassword diisi password.Hash.
func NewService(users domain.UserRepository, hashPassword func(password string) string) *Service {
	return &Service{users: users, hashPassword: hashPassword}
}

// Register mendaftarkan akun ber-role user beserta wallet-nya.
// Role tidak pernah datang dari client, jadi endpoint ini tidak bisa membuat admin.
func (s *Service) Register(ctx context.Context, email, password string) (domain.User, error) {
	// Normalisasi lebih dulu, supaya " Juna@X.id " divalidasi dan disimpan sebagai "juna@x.id".
	email = domain.NormalizeEmail(email)
	if !validEmail(email) {
		return domain.User{}, ErrInvalidEmail
	}
	// Validasi sebelum hashing: input yang pasti ditolak tidak perlu membayar biaya Argon2id.
	if !validPassword(password) {
		return domain.User{}, ErrInvalidPassword
	}

	// Sengaja tanpa SELECT "email sudah ada?" lebih dulu: dua request bersamaan bisa
	// sama-sama lolos cek itu. Constraint UNIQUE di database yang menjadi penentu.
	return s.users.CreateUserWithWallet(ctx, email, s.hashPassword(password))
}

func validEmail(email string) bool {
	if len(email) > maxEmailLength {
		return false
	}
	addr, err := mail.ParseAddress(email)
	// ParseAddress juga menerima bentuk "Juna <juna@x.id>", jadi hasilnya harus sama persis dengan input.
	return err == nil && addr.Address == email
}

// validPassword mewajibkan 8-128 karakter (bukan byte) dengan minimal satu huruf dan satu angka.
func validPassword(password string) bool {
	length := utf8.RuneCountInString(password)
	if length < minPasswordLength || length > maxPasswordLength {
		return false
	}

	var hasLetter, hasDigit bool
	for _, r := range password {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}
