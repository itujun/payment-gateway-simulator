package auth

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
)

// Error login. ErrInvalidCredentials sengaja tidak membedakan email tidak terdaftar
// dan password salah, supaya penyerang tidak bisa menebak email mana yang punya akun.
var (
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	ErrAccountDisabled    = errors.New("auth: account disabled")
)

// TokenIssuer membuat token sesi login. Di production diisi *token.Manager.
type TokenIssuer interface {
	NewAccessToken(userID uuid.UUID, role domain.Role) (token.AccessToken, error)
	NewRefreshToken() token.RefreshToken
}

// LoginResult adalah hasil login dan refresh. RefreshToken.Token adalah nilai asli yang hanya ada di sini;
// database hanya menyimpan hash-nya.
type LoginResult struct {
	User         domain.User
	AccessToken  token.AccessToken
	RefreshToken token.RefreshToken
}

// Login memeriksa email dan password, lalu membuat access token dan refresh token baru.
func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	// Format password tidak divalidasi ulang: aturan bisa berubah, dan akun lama tetap bisa login.
	// Batas panjang tetap dicek, supaya input raksasa tidak membebani Argon2id.
	if utf8.RuneCountInString(password) > maxPasswordLength {
		return LoginResult{}, ErrInvalidCredentials
	}

	user, err := s.users.GetUserByEmail(ctx, domain.NormalizeEmail(email))
	if errors.Is(err, domain.ErrUserNotFound) {
		// Argon2id tetap dijalankan, supaya waktu respons email tidak terdaftar
		// sama lamanya dengan password salah.
		_, _ = s.passwords.Verify(password, s.dummyHash)
		return LoginResult{}, ErrInvalidCredentials
	}
	if err != nil {
		return LoginResult{}, err
	}

	ok, err := s.passwords.Verify(password, user.PasswordHash)
	if err != nil {
		return LoginResult{}, fmt.Errorf("verify password: %w", err)
	}
	if !ok {
		return LoginResult{}, ErrInvalidCredentials
	}
	// Dicek setelah password terbukti benar: hanya pemilik akun yang boleh tahu akunnya nonaktif.
	if !user.IsActive {
		return LoginResult{}, ErrAccountDisabled
	}

	accessToken, err := s.tokens.NewAccessToken(user.ID, user.Role)
	if err != nil {
		return LoginResult{}, err
	}
	refreshToken := s.tokens.NewRefreshToken()
	if err := s.refreshTokens.CreateRefreshToken(ctx, user.ID, refreshToken.Hash, refreshToken.ExpiresAt); err != nil {
		return LoginResult{}, err
	}
	return LoginResult{
		User:         user,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
	}, nil
}
