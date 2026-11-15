package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// RefreshTokenRepository menyimpan refresh token login dashboard.
// Yang disimpan hanya hash-nya, jadi isi tabel yang bocor tidak bisa dipakai untuk login.
type RefreshTokenRepository interface {
	// CreateRefreshToken mencatat refresh token baru milik userID.
	CreateRefreshToken(ctx context.Context, userID uuid.UUID, tokenHash string, expiresAt time.Time) error
}
