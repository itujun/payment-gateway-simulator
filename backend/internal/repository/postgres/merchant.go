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
// ditolak tanpa mengubah apa pun (lihat updateActiveMerchant).
func (r *MerchantRepository) UpdateMerchantAPIKey(ctx context.Context, userID uuid.UUID, hash, prefix string) error {
	err := r.updateActiveMerchant(ctx, userID, func(queries *sqlcgen.Queries, merchantID uuid.UUID) error {
		return queries.UpdateMerchantAPIKey(ctx, sqlcgen.UpdateMerchantAPIKeyParams{
			ID:           merchantID,
			APIKeyHash:   hash,
			APIKeyPrefix: prefix,
		})
	})
	if err != nil {
		return fmt.Errorf("update merchant api key: %w", err)
	}
	return nil
}

// UpdateMerchantCallbackURL mengganti callback default merchant akun userID dan mengembalikan profil
// setelah diubah. Akun nonaktif ditolak tanpa mengubah apa pun (lihat updateActiveMerchant).
func (r *MerchantRepository) UpdateMerchantCallbackURL(ctx context.Context, userID uuid.UUID, url string) (domain.Merchant, error) {
	var updated sqlcgen.Merchant
	err := r.updateActiveMerchant(ctx, userID, func(queries *sqlcgen.Queries, merchantID uuid.UUID) error {
		var err error
		updated, err = queries.UpdateMerchantCallbackURL(ctx, sqlcgen.UpdateMerchantCallbackURLParams{
			ID:          merchantID,
			CallbackURL: url,
		})
		return err
	})
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("update merchant callback url: %w", err)
	}
	return toDomainMerchant(updated)
}

// updateActiveMerchant menjalankan update pada baris merchant akun userID di dalam satu transaction,
// hanya bila akun pemiliknya aktif. Baris merchant dikunci supaya cek dan UPDATE mengenai baris yang
// sama dan perubahan bersamaan antre. Baris users tidak ikut dikunci: akun yang dinonaktifkan tepat
// saat update berjalan tetap aman, karena setiap request membaca is_active lagi.
func (r *MerchantRepository) updateActiveMerchant(
	ctx context.Context, userID uuid.UUID, update func(queries *sqlcgen.Queries, merchantID uuid.UUID) error,
) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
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
		return update(queries, row.Merchant.ID)
	})
}
