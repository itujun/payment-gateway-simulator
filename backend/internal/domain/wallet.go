package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Wallet adalah dompet milik User ber-role user (relasi 1:1).
// Balance tidak pernah diubah tanpa mencatat baris Transaction di transaction yang sama.
type Wallet struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Balance   Money
	CreatedAt time.Time
	UpdatedAt time.Time
}

// WalletRepository membaca dan mengubah wallet user.
type WalletRepository interface {
	// GetWalletByUserID mengambil wallet milik akun userID. Error yang mungkin:
	//   - ErrWalletNotFound: akun tidak ada, atau bukan role user (merchant dan admin tidak punya wallet).
	//   - ErrUserInactive: akun pemilik wallet sudah dinonaktifkan.
	GetWalletByUserID(ctx context.Context, userID uuid.UUID) (Wallet, error)
}
