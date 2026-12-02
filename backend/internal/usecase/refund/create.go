package refund

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// MaxReasonLength adalah batas alasan refund dalam karakter, sama dengan CHECK kolom
// refunds.reason (char_length, bukan byte).
const MaxReasonLength = 255

// ErrInvalidReason berarti alasan refund lebih dari MaxReasonLength karakter.
var ErrInvalidReason = errors.New("refund: invalid reason")

// errMissingReference berarti Create dipanggil tanpa ReferenceID. Itu bug penyusunan route
// (middleware Idempotency tidak terpasang), bukan kesalahan client: tanpa pengecekan ini semua
// refund berbagi uuid.Nil, dan refund kedua ditolak sebagai reference yang terpakai.
var errMissingReference = errors.New("refund: missing reference ID")

// CreateInput adalah permintaan me-refund penuh invoice PaymentID. Satu bentuk untuk dua pintu
// (Payment API dengan API key dan dashboard dengan JWT).
type CreateInput struct {
	// MerchantUserID selalu dari identitas pemanggil (API key atau access token), bukan dari body,
	// jadi merchant hanya bisa me-refund invoice tokonya sendiri.
	MerchantUserID uuid.UUID
	PaymentID      uuid.UUID
	// Reason masih mentah dari client; kosong (atau hanya spasi) berarti tanpa alasan.
	Reason string
	// ReferenceID dari middleware Idempotency (UUIDv5 user + endpoint + Idempotency-Key).
	ReferenceID uuid.UUID
}

// Create me-refund penuh invoice milik merchant pemanggil. Input yang pasti ditolak berhenti
// sebelum database dibaca; semua aturan uang (status invoice, saldo, kepemilikan) diperiksa
// repository pada baris yang terkunci.
//
// Refund yang dicoba tetapi gagal (saldo merchant kurang, wallet pembayar melewati batas) bukan
// error: hasilnya Refund berstatus failed yang tercatat, sama seperti succeeded.
//
// Setelah refund tercatat, processed dibunyikan. Event sudah tersimpan di outbox bersama refund,
// jadi bunyi ini hanya mempercepat pengiriman. Retry yang menerima refund lama juga membunyikannya,
// dan itu tidak apa-apa.
// Error:
//   - ErrInvalidReason: alasan terlalu panjang.
//   - error dari GetMerchantByUserID diteruskan apa adanya: domain.ErrMerchantNotFound bila akun
//     bukan merchant, domain.ErrUserInactive bila akunnya nonaktif. Jalur JWT butuh cek ini, karena
//     access token tetap berlaku sampai 15 menit setelah akun dinonaktifkan.
//   - error dari RefundPayment diteruskan apa adanya (lihat domain.RefundRepository).
func (s *Service) Create(ctx context.Context, in CreateInput) (domain.Refund, error) {
	if in.ReferenceID == uuid.Nil {
		return domain.Refund{}, errMissingReference
	}
	reason, err := parseReason(in.Reason)
	if err != nil {
		return domain.Refund{}, err
	}

	merchant, err := s.merchants.GetMerchantByUserID(ctx, in.MerchantUserID)
	if err != nil {
		return domain.Refund{}, err
	}
	refund, err := s.refunds.RefundPayment(ctx, domain.RefundRequest{
		PaymentRequestID: in.PaymentID,
		MerchantID:       merchant.ID,
		Reason:           reason,
		ReferenceID:      in.ReferenceID,
	})
	if err != nil {
		return domain.Refund{}, err
	}
	if s.processed != nil {
		s.processed.Notify()
	}
	return refund, nil
}

// parseReason merapikan alasan refund. Kosong setelah di-trim menjadi nil (disimpan NULL), karena
// kolom reason menolak teks kosong.
func parseReason(raw string) (*string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > MaxReasonLength {
		return nil, ErrInvalidReason
	}
	return &trimmed, nil
}
