package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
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
