package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RefreshTokenRepository mengimplementasikan domain.RefreshTokenRepository dengan query hasil sqlc.
type RefreshTokenRepository struct {
	pool *pgxpool.Pool
}

// NewRefreshTokenRepository membuat RefreshTokenRepository di atas pool yang sudah terhubung.
func NewRefreshTokenRepository(pool *pgxpool.Pool) *RefreshTokenRepository {
	return &RefreshTokenRepository{pool: pool}
}

// CreateRefreshToken menyimpan hash refresh token. Kolom revoked dan created_at diisi default database.
func (r *RefreshTokenRepository) CreateRefreshToken(ctx context.Context, userID uuid.UUID, tokenHash string, expiresAt time.Time) error {
	err := sqlcgen.New(r.pool).CreateRefreshToken(ctx, sqlcgen.CreateRefreshTokenParams{
		UserID:    userID,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return fmt.Errorf("create refresh token: %w", err)
	}
	return nil
}

// RevokeRefreshToken mencabut satu token lewat hash-nya. Cukup satu UPDATE tanpa transaction
// dan tanpa lock user: hanya satu baris yang dikunci, jadi tidak bisa membentuk deadlock dengan rotation.
func (r *RefreshTokenRepository) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	if err := sqlcgen.New(r.pool).RevokeRefreshTokenByHash(ctx, tokenHash); err != nil {
		return fmt.Errorf("revoke refresh token: %w", err)
	}
	return nil
}

// RotateRefreshToken menukar token lama dengan token baru dalam satu transaction.
// Baris user dikunci lebih dulu, jadi semua rotation milik satu user berjalan bergiliran.
// Tanpa lock ini, pencabutan semua token (saat pemakaian ulang) bisa melewatkan token baru
// yang sedang disimpan transaction lain dan belum di-COMMIT.
func (r *RefreshTokenRepository) RotateRefreshToken(ctx context.Context, oldHash, newHash string, newExpiresAt time.Time) (domain.User, error) {
	var (
		owner sqlcgen.User
		// rejected diisi bila token ditolak tapi perubahannya tetap harus di-COMMIT
		// (pencabutan token). Mengembalikan error dari BeginFunc berarti ROLLBACK.
		rejected error
	)
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		old, err := queries.GetRefreshTokenByHash(ctx, oldHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrRefreshTokenNotFound
		}
		if err != nil {
			return err
		}
		if !old.ExpiresAt.After(time.Now()) {
			return domain.ErrRefreshTokenNotFound
		}

		owner, err = queries.LockUserByID(ctx, old.UserID)
		if err != nil {
			return err
		}

		// Kolom revoked tidak dibaca dari baris di atas: baris itu dibaca sebelum lock,
		// jadi bisa sudah basi. UPDATE ini melihat nilai terbaru.
		revoked, err := queries.RevokeRefreshToken(ctx, old.ID)
		if err != nil {
			return err
		}
		if revoked == 0 {
			rejected = domain.ErrRefreshTokenReused
			return queries.RevokeUserRefreshTokens(ctx, owner.ID)
		}
		if !owner.IsActive {
			rejected = domain.ErrUserInactive
			return nil
		}

		return queries.CreateRefreshToken(ctx, sqlcgen.CreateRefreshTokenParams{
			UserID:    owner.ID,
			TokenHash: newHash,
			ExpiresAt: newExpiresAt,
		})
	})
	if errors.Is(err, domain.ErrRefreshTokenNotFound) {
		return domain.User{}, err
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("rotate refresh token: %w", err)
	}
	if rejected != nil {
		return domain.User{}, rejected
	}
	return toDomainUser(owner), nil
}
