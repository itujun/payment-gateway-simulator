package auth

import (
	"context"

	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
)

// Logout mencabut refresh token sesi ini, jadi token itu tidak bisa ditukar lagi lewat Refresh.
// Sesi lain milik user yang sama tetap berlaku. Access token yang sudah terbit tetap berlaku
// sampai habis (maks. 15 menit), karena JWT tidak bisa dicabut; client wajib membuangnya.
func (s *Service) Logout(ctx context.Context, refreshToken string) error {
	return s.refreshTokens.RevokeRefreshToken(ctx, token.HashRefreshToken(refreshToken))
}
