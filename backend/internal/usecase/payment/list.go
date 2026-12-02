package payment

import (
	"context"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

// ListForMerchantInput adalah permintaan daftar invoice dashboard merchant. Limit dan Cursor masih
// berupa teks dari query string; teks kosong berarti tidak dikirim client.
type ListForMerchantInput struct {
	// MerchantUserID selalu dari access token, jadi merchant hanya bisa melihat invoice tokonya sendiri.
	MerchantUserID uuid.UUID
	// Limit adalah jumlah invoice per halaman, 1 sampai keyset.MaxLimit; kosong = keyset.DefaultLimit.
	Limit string
	// Cursor adalah NextCursor dari halaman sebelumnya; kosong = halaman pertama.
	Cursor string
}

// MerchantPaymentPage adalah satu halaman invoice merchant, terbaru lebih dulu.
type MerchantPaymentPage struct {
	// Payments berstatus efektif (lihat domain.PaymentRequest.StatusAt).
	Payments []domain.MerchantPaymentRequest
	// NextCursor kosong berarti ini halaman terakhir.
	NextCursor string
}

// ListForMerchant mengambil satu halaman invoice milik merchant pemanggil beserta event webhook
// terbaru masing-masing. Limit dan cursor diperiksa sebelum database disentuh. Hanya membaca, tanpa
// lock. Error:
//   - domain.ErrInvalidPageLimit, domain.ErrInvalidCursor: query dari client tidak sah.
//   - error dari GetMerchantByUserID diteruskan apa adanya (ErrMerchantNotFound, ErrUserInactive).
func (s *Service) ListForMerchant(ctx context.Context, in ListForMerchantInput) (MerchantPaymentPage, error) {
	limit, err := keyset.ParseLimit(in.Limit)
	if err != nil {
		return MerchantPaymentPage{}, err
	}
	cursor, err := keyset.ParseCursor(in.Cursor)
	if err != nil {
		return MerchantPaymentPage{}, err
	}
	merchant, err := s.merchants.GetMerchantByUserID(ctx, in.MerchantUserID)
	if err != nil {
		return MerchantPaymentPage{}, err
	}

	// Minta satu baris lebih supaya keyset.Page tahu masih ada halaman berikutnya.
	rows, err := s.payments.ListMerchantPaymentRequests(ctx, merchant.ID, domain.PageFilter{Cursor: cursor, Limit: limit + 1})
	if err != nil {
		return MerchantPaymentPage{}, err
	}
	rows, next := keyset.Page(rows, limit, func(r domain.MerchantPaymentRequest) domain.Cursor {
		return domain.Cursor{CreatedAt: r.Invoice.CreatedAt, ID: r.Invoice.ID}
	})
	// Status efektif dihitung setelah halaman dipotong: cursor tetap posisi baris, tidak bergantung
	// status. Satu jam untuk seluruh halaman, supaya dua invoice dengan batas sama tidak berbeda status.
	now := s.now()
	for i := range rows {
		rows[i].Invoice.Status = rows[i].Invoice.StatusAt(now)
	}
	return MerchantPaymentPage{Payments: rows, NextCursor: next}, nil
}
