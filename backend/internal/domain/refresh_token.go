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

	// RotateRefreshToken mencabut token lama (oldHash) dan menyimpan penggantinya dalam satu transaksi,
	// lalu mengembalikan pemiliknya. Setiap token hanya bisa ditukar sekali. Error yang mungkin:
	//   - ErrRefreshTokenNotFound: token tidak dikenal atau kedaluwarsa; tidak ada yang berubah.
	//   - ErrRefreshTokenReused: token sudah pernah dicabut; semua token milik user ikut dicabut.
	//   - ErrUserInactive: akun nonaktif; token lama dicabut, pengganti tidak disimpan.
	RotateRefreshToken(ctx context.Context, oldHash, newHash string, newExpiresAt time.Time) (User, error)

	// RevokeRefreshToken mencabut satu refresh token (logout). Token yang tidak dikenal, kedaluwarsa,
	// atau sudah dicabut bukan error: hasil akhirnya sama, token itu tidak bisa dipakai lagi.
	RevokeRefreshToken(ctx context.Context, tokenHash string) error
}
