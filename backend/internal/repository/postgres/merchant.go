package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MerchantRepository membaca dan mengubah profil merchant dengan query hasil sqlc.
type MerchantRepository struct {
	pool *pgxpool.Pool
}

// NewMerchantRepository membuat MerchantRepository di atas pool yang sudah terhubung.
func NewMerchantRepository(pool *pgxpool.Pool) *MerchantRepository {
	return &MerchantRepository{pool: pool}
}

// GetMerchantByAPIKeyHash mencari merchant pemilik API key lewat hash-nya, beserta status akun
// pemiliknya dalam satu query. Hash tidak dikenal berarti API key salah atau sudah dirotasi.
func (r *MerchantRepository) GetMerchantByAPIKeyHash(ctx context.Context, hash string) (domain.Merchant, error) {
	row, err := sqlcgen.New(r.pool).GetMerchantByAPIKeyHash(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Merchant{}, domain.ErrMerchantNotFound
	}
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("get merchant by api key hash: %w", err)
	}
	if !row.IsActive {
		return domain.Merchant{}, domain.ErrUserInactive
	}
	return toDomainMerchant(row.Merchant)
}

// GetMerchantByUserID mencari merchant milik akun userID, beserta status akun pemiliknya dalam satu
// query. Akun yang tidak ada dan akun role user sama-sama tidak punya baris merchant.
func (r *MerchantRepository) GetMerchantByUserID(ctx context.Context, userID uuid.UUID) (domain.Merchant, error) {
	row, err := sqlcgen.New(r.pool).GetMerchantByUserID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Merchant{}, domain.ErrMerchantNotFound
	}
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("get merchant by user id: %w", err)
	}
	if !row.IsActive {
		return domain.Merchant{}, domain.ErrUserInactive
	}
	return toDomainMerchant(row.Merchant)
}

// UpdateMerchantAPIKey mengganti hash dan prefix API key milik merchant akun userID. Akun nonaktif
// ditolak tanpa mengubah apa pun. Baris merchant dikunci supaya cek dan UPDATE mengenai baris yang
// sama dan rotasi bersamaan antre. Baris users tidak ikut dikunci: akun yang dinonaktifkan tepat saat
// rotasi berjalan tetap aman, karena APIKeyAuth membaca is_active di setiap request.
func (r *MerchantRepository) UpdateMerchantAPIKey(ctx context.Context, userID uuid.UUID, hash, prefix string) error {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		row, err := queries.LockMerchantByUserID(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrMerchantNotFound
		}
		if err != nil {
			return err
		}
		if !row.IsActive {
			return domain.ErrUserInactive
		}
		return queries.UpdateMerchantAPIKey(ctx, sqlcgen.UpdateMerchantAPIKeyParams{
			ID:           row.Merchant.ID,
			APIKeyHash:   hash,
			APIKeyPrefix: prefix,
		})
	})
	if err != nil {
		return fmt.Errorf("update merchant api key: %w", err)
	}
	return nil
}
