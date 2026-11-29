// Package merchant berisi logika bisnis dashboard merchant: pengaturan akun dan kredensial.
package merchant

import (
	"context"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// APIKeyIssuer membuat API key baru. Di production diisi *credential.Issuer.
type APIKeyIssuer interface {
	NewAPIKey() domain.APIKey
}

// Service menjalankan alur dashboard merchant.
type Service struct {
	merchants domain.MerchantRepository
	keys      APIKeyIssuer
}

// NewService membuat Service. Di production, merchants diisi *postgres.MerchantRepository.
func NewService(merchants domain.MerchantRepository, keys APIKeyIssuer) *Service {
	return &Service{merchants: merchants, keys: keys}
}

// RotateAPIKey mengganti API key merchant milik userID dan mengembalikan key baru. Plaintext-nya
// hanya ada di nilai kembalian ini; database hanya menyimpan hash dan prefix. Key lama langsung
// ditolak Payment API, jadi ini juga jalan keluar bila key hilang atau bocor.
// userID selalu dari access token, jadi merchant hanya bisa merotasi key-nya sendiri.
// Error dari repository diteruskan apa adanya: domain.ErrMerchantNotFound bila akun bukan merchant,
// dan domain.ErrUserInactive bila akunnya nonaktif.
func (s *Service) RotateAPIKey(ctx context.Context, userID uuid.UUID) (domain.APIKey, error) {
	key := s.keys.NewAPIKey()
	if err := s.merchants.UpdateMerchantAPIKey(ctx, userID, key.Hash, key.Prefix); err != nil {
		return domain.APIKey{}, err
	}
	return key, nil
}
