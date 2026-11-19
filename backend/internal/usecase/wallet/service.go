// Package wallet berisi logika bisnis wallet user: melihat saldo, dan transfer (T1.10).
package wallet

import (
	"context"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Service menjalankan alur wallet.
type Service struct {
	wallets domain.WalletRepository
}

// NewService membuat Service. Di production, wallets diisi *postgres.WalletRepository.
func NewService(wallets domain.WalletRepository) *Service {
	return &Service{wallets: wallets}
}

// GetWallet mengambil wallet milik userID beserta saldonya, dibaca langsung dari database.
// userID selalu dari access token, bukan input client, jadi user hanya bisa melihat wallet-nya sendiri.
// Error dari repository diteruskan apa adanya: domain.ErrWalletNotFound bila akun tidak punya wallet,
// dan domain.ErrUserInactive bila akunnya nonaktif.
func (s *Service) GetWallet(ctx context.Context, userID uuid.UUID) (domain.Wallet, error) {
	return s.wallets.GetWalletByUserID(ctx, userID)
}
