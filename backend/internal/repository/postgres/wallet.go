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

// WalletRepository mengimplementasikan domain.WalletRepository dengan query hasil sqlc.
type WalletRepository struct {
	pool *pgxpool.Pool
}

// NewWalletRepository membuat WalletRepository di atas pool yang sudah terhubung.
func NewWalletRepository(pool *pgxpool.Pool) *WalletRepository {
	return &WalletRepository{pool: pool}
}

// GetWalletByUserID membaca wallet beserta status akun pemiliknya dalam satu query.
// Baris tidak ditemukan berarti akun tidak ada atau bukan role user: keduanya ErrWalletNotFound.
func (r *WalletRepository) GetWalletByUserID(ctx context.Context, userID uuid.UUID) (domain.Wallet, error) {
	row, err := sqlcgen.New(r.pool).GetWalletByUserID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Wallet{}, domain.ErrWalletNotFound
	}
	if err != nil {
		return domain.Wallet{}, fmt.Errorf("get wallet by user id: %w", err)
	}
	if !row.IsActive {
		return domain.Wallet{}, domain.ErrUserInactive
	}
	return toDomainWallet(row.Wallet)
}

// toDomainWallet menyalin baris wallets ke entitas domain. Error hanya muncul bila
// balance tidak bisa diubah ke Money tanpa kehilangan nilai.
func toDomainWallet(w sqlcgen.Wallet) (domain.Wallet, error) {
	balance, err := moneyFromNumeric(w.Balance)
	if err != nil {
		return domain.Wallet{}, fmt.Errorf("wallet %s balance: %w", w.ID, err)
	}
	return domain.Wallet{
		ID:        w.ID,
		UserID:    w.UserID,
		Balance:   balance,
		CreatedAt: w.CreatedAt.UTC(),
		UpdatedAt: w.UpdatedAt.UTC(),
	}, nil
}
