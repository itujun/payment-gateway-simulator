package admin

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// ErrAccountNotFound berarti akun yang ingin diubah statusnya tidak ada. Sengaja terpisah dari
// domain.ErrUserNotFound, yang dari requireActiveAdmin berarti akun admin pemanggil sudah hilang:
// yang pertama 404 (salah ID), yang kedua 401 (sesi tidak sah).
var ErrAccountNotFound = errors.New("admin: account not found")

// SetAccountStatusInput adalah permintaan mengaktifkan atau menonaktifkan satu akun.
type SetAccountStatusInput struct {
	// AdminUserID selalu dari access token.
	AdminUserID uuid.UUID
	// TargetUserID adalah ID akun yang diubah, dari path.
	TargetUserID uuid.UUID
	// IsActive adalah status baru. Mengirim status yang sudah berlaku tetap diterima (idempoten).
	IsActive bool
}

// SetAccountStatus mengubah status akun user atau merchant. Akun yang dinonaktifkan langsung ditolak
// di login, refresh, route yang membaca ulang akun (mis. /me, wallet, API key merchant), dan semua
// sesinya dicabut; access token yang sudah terbit tetap sah sampai habis (15 menit). Error:
//   - domain.ErrUserNotFound / domain.ErrUserInactive: admin pemanggil hilang atau nonaktif,
//   - ErrAccountNotFound: akun target tidak ada,
//   - domain.ErrAdminAccountProtected: akun target adalah admin (termasuk diri sendiri),
//   - error lain dari repository.
func (s *Service) SetAccountStatus(ctx context.Context, in SetAccountStatusInput) (domain.User, error) {
	if err := s.requireActiveAdmin(ctx, in.AdminUserID); err != nil {
		return domain.User{}, err
	}
	user, err := s.accounts.SetAccountActive(ctx, in.TargetUserID, in.IsActive)
	if errors.Is(err, domain.ErrUserNotFound) {
		return domain.User{}, ErrAccountNotFound
	}
	if err != nil {
		return domain.User{}, err
	}
	return user, nil
}
