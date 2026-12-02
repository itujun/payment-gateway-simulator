package refund

import (
	"context"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

// ListForMerchantInput adalah permintaan riwayat refund dashboard merchant. Limit dan Cursor masih
// berupa teks dari query string; teks kosong berarti tidak dikirim client.
type ListForMerchantInput struct {
	// MerchantUserID selalu dari access token, jadi merchant hanya bisa melihat refund tokonya sendiri.
	MerchantUserID uuid.UUID
	// Limit adalah jumlah refund per halaman, 1 sampai keyset.MaxLimit; kosong = keyset.DefaultLimit.
	Limit string
	// Cursor adalah NextCursor dari halaman sebelumnya; kosong = halaman pertama.
	Cursor string
}

// MerchantRefundPage adalah satu halaman riwayat refund merchant, terbaru lebih dulu.
type MerchantRefundPage struct {
	// Refunds berisi refund succeeded dan failed: keduanya sudah dicoba dan tercatat (PRD US5.4).
	Refunds []domain.MerchantRefund
	// NextCursor kosong berarti ini halaman terakhir.
	NextCursor string
}

// ListForMerchant mengambil satu halaman riwayat refund milik merchant pemanggil. Limit dan cursor
// diperiksa sebelum database disentuh. Hanya membaca, tanpa lock. Error:
//   - domain.ErrInvalidPageLimit, domain.ErrInvalidCursor: query dari client tidak sah.
//   - error dari GetMerchantByUserID diteruskan apa adanya (ErrMerchantNotFound, ErrUserInactive).
func (s *Service) ListForMerchant(ctx context.Context, in ListForMerchantInput) (MerchantRefundPage, error) {
	limit, err := keyset.ParseLimit(in.Limit)
	if err != nil {
		return MerchantRefundPage{}, err
	}
	cursor, err := keyset.ParseCursor(in.Cursor)
	if err != nil {
		return MerchantRefundPage{}, err
	}
	merchant, err := s.merchants.GetMerchantByUserID(ctx, in.MerchantUserID)
	if err != nil {
		return MerchantRefundPage{}, err
	}

	// Minta satu baris lebih supaya keyset.Page tahu masih ada halaman berikutnya.
	rows, err := s.refunds.ListMerchantRefunds(ctx, merchant.ID, domain.PageFilter{Cursor: cursor, Limit: limit + 1})
	if err != nil {
		return MerchantRefundPage{}, err
	}
	rows, next := keyset.Page(rows, limit, func(r domain.MerchantRefund) domain.Cursor {
		return domain.Cursor{CreatedAt: r.Refund.CreatedAt, ID: r.Refund.ID}
	})
	return MerchantRefundPage{Refunds: rows, NextCursor: next}, nil
}
