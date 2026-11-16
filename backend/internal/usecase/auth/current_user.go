package auth

import (
	"context"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// CurrentUser mengambil akun pemilik access token dari database, bukan dari isi token,
// jadi status terbaru (mis. akun baru dinonaktifkan) langsung terlihat.
// Mengembalikan domain.ErrUserNotFound bila akunnya tidak ada, dan ErrAccountDisabled bila nonaktif.
func (s *Service) CurrentUser(ctx context.Context, userID uuid.UUID) (domain.User, error) {
	user, err := s.users.GetUserByID(ctx, userID)
	if err != nil {
		return domain.User{}, err
	}
	if !user.IsActive {
		return domain.User{}, ErrAccountDisabled
	}
	return user, nil
}
