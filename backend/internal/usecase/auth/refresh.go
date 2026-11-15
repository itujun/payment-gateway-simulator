package auth

import (
	"context"
	"errors"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
)

// Error refresh. Keduanya berarti client harus login ulang. ErrRefreshTokenReused dipisah
// supaya handler bisa mencatatnya sebagai tanda token dicuri.
var (
	ErrInvalidRefreshToken = errors.New("auth: invalid refresh token")
	ErrRefreshTokenReused  = errors.New("auth: refresh token reused")
)

// Refresh menukar refresh token dengan access token dan refresh token baru (rotation).
// Token lama langsung dicabut, jadi setiap refresh token hanya bisa dipakai sekali.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (LoginResult, error) {
	// Token pengganti dibuat lebih dulu, supaya pencabutan token lama dan penyimpanan
	// penggantinya terjadi dalam satu transaction di repository.
	next := s.tokens.NewRefreshToken()
	user, err := s.refreshTokens.RotateRefreshToken(ctx, token.HashRefreshToken(refreshToken), next.Hash, next.ExpiresAt)
	switch {
	case errors.Is(err, domain.ErrRefreshTokenNotFound):
		return LoginResult{}, ErrInvalidRefreshToken
	case errors.Is(err, domain.ErrRefreshTokenReused):
		return LoginResult{}, ErrRefreshTokenReused
	case errors.Is(err, domain.ErrUserInactive):
		// Berbeda dengan login, di sini pemegang token sudah terbukti pemilik akun.
		return LoginResult{}, ErrAccountDisabled
	case err != nil:
		return LoginResult{}, err
	}

	// Bila gagal di sini, token lama sudah dicabut: user cukup login ulang.
	accessToken, err := s.tokens.NewAccessToken(user.ID, user.Role)
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{
		User:         user,
		AccessToken:  accessToken,
		RefreshToken: next,
	}, nil
}
