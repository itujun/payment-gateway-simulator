// Package auth berisi logika bisnis registrasi dan autentikasi akun.
package auth

import (
	"context"
	"errors"
	"net/mail"
	"strings"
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
	// "PT" saja sudah nama bisnis yang sah; 100 karakter cukup untuk nama resmi yang panjang.
	minBusinessNameLength = 2
	maxBusinessNameLength = 100
)

// Error validasi input. Handler memetakannya ke 400.
var (
	ErrInvalidEmail        = errors.New("auth: invalid email")
	ErrInvalidPassword     = errors.New("auth: invalid password")
	ErrInvalidBusinessName = errors.New("auth: invalid business name")
)

// CredentialIssuer membuat kredensial merchant baru. Di production diisi *credential.Issuer.
type CredentialIssuer interface {
	NewMerchantCredentials() domain.MerchantCredentials
}

// MerchantRegistration adalah hasil registrasi merchant.
// APIKey adalah nilai asli yang hanya ada di sini; database hanya menyimpan hash-nya.
type MerchantRegistration struct {
	User     domain.User
	Merchant domain.Merchant
	APIKey   string
}

// PasswordHasher meng-hash dan memverifikasi password. Di production diisi password.Hasher.
// Berupa interface supaya test tidak perlu menjalankan Argon2id yang lambat.
type PasswordHasher interface {
	Hash(password string) string
	Verify(password, encoded string) (bool, error)
}

// Service menjalankan alur registrasi dan autentikasi.
type Service struct {
	users         domain.UserRepository
	refreshTokens domain.RefreshTokenRepository
	passwords     PasswordHasher
	credentials   CredentialIssuer
	tokens        TokenIssuer
	// dummyHash dipakai Login saat email tidak terdaftar (lihat login.go).
	dummyHash string
}

// NewService membuat Service. Di production, passwords diisi password.Hasher,
// credentials diisi *credential.Issuer, dan tokens diisi *token.Manager.
func NewService(
	users domain.UserRepository,
	refreshTokens domain.RefreshTokenRepository,
	passwords PasswordHasher,
	credentials CredentialIssuer,
	tokens TokenIssuer,
) *Service {
	return &Service{
		users:         users,
		refreshTokens: refreshTokens,
		passwords:     passwords,
		credentials:   credentials,
		tokens:        tokens,
		// Dibuat sekali saat start dengan parameter Argon2id yang sama dengan hash asli,
		// jadi verifikasinya memakan waktu yang sama. Password-nya tidak penting: hasilnya diabaikan.
		dummyHash: passwords.Hash("paywaysim-dummy-password"),
	}
}

// Register mendaftarkan akun ber-role user beserta wallet-nya.
// Role tidak pernah datang dari client, jadi endpoint ini tidak bisa membuat admin.
func (s *Service) Register(ctx context.Context, email, password string) (domain.User, error) {
	email, err := validateAccount(email, password)
	if err != nil {
		return domain.User{}, err
	}

	// Sengaja tanpa SELECT "email sudah ada?" lebih dulu: dua request bersamaan bisa
	// sama-sama lolos cek itu. Constraint UNIQUE di database yang menjadi penentu.
	return s.users.CreateUserWithWallet(ctx, email, s.passwords.Hash(password))
}

// RegisterMerchant mendaftarkan akun ber-role merchant beserta API key dan webhook secret-nya.
func (s *Service) RegisterMerchant(ctx context.Context, email, password, businessName string) (MerchantRegistration, error) {
	email, err := validateAccount(email, password)
	if err != nil {
		return MerchantRegistration{}, err
	}
	businessName = strings.TrimSpace(businessName)
	if !validBusinessName(businessName) {
		return MerchantRegistration{}, ErrInvalidBusinessName
	}

	creds := s.credentials.NewMerchantCredentials()
	// APIKey sengaja tidak ikut ke repository: yang disimpan hanya hash dan prefix-nya.
	user, merchant, err := s.users.CreateUserWithMerchant(ctx, email, s.passwords.Hash(password), domain.Merchant{
		BusinessName:           businessName,
		APIKeyHash:             creds.APIKeyHash,
		APIKeyPrefix:           creds.APIKeyPrefix,
		WebhookSecretEncrypted: creds.WebhookSecretEncrypted,
	})
	if err != nil {
		return MerchantRegistration{}, err
	}
	return MerchantRegistration{User: user, Merchant: merchant, APIKey: creds.APIKey}, nil
}

// validateAccount memeriksa email dan password, lalu mengembalikan email yang sudah dinormalisasi.
// Dipanggil sebelum hashing: input yang pasti ditolak tidak perlu membayar biaya Argon2id.
func validateAccount(email, password string) (string, error) {
	// Normalisasi lebih dulu, supaya " Juna@X.id " divalidasi dan disimpan sebagai "juna@x.id".
	email = domain.NormalizeEmail(email)
	if !validEmail(email) {
		return "", ErrInvalidEmail
	}
	if !validPassword(password) {
		return "", ErrInvalidPassword
	}
	return email, nil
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

// validBusinessName mewajibkan 2-100 karakter tanpa karakter kontrol (mis. enter atau tab),
// karena nama ini tampil di dashboard dan halaman checkout.
func validBusinessName(name string) bool {
	length := utf8.RuneCountInString(name)
	if length < minBusinessNameLength || length > maxBusinessNameLength {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
