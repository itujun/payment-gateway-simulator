package wallet

import (
	"context"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Batas nominal satu top-up, dalam sen (rupiah × 100). Setara batas top-up e-wallet di Indonesia.
const (
	minTopupAmount domain.Money = 10_000 * 100     // Rp10.000
	maxTopupAmount domain.Money = 10_000_000 * 100 // Rp10.000.000
)

// parseTopupAmount membaca nominal top-up dari teks client. Aturannya dipakai bersama top-up
// simulasi dan top-up Midtrans (T1.13), supaya jalur cadangan berperilaku sama dengan jalur asli:
//   - formatnya sama dengan transfer (domain.ParseMoney), selain itu domain.ErrInvalidMoney;
//   - rupiah utuh, karena gross_amount IDR di Midtrans wajib bilangan bulat ("10000.00" boleh,
//     "10000.50" tidak);
//   - minTopupAmount sampai maxTopupAmount, termasuk kedua batasnya.
//
// Pelanggaran aturan kedua dan ketiga sama-sama domain.ErrInvalidTopupAmount, karena client
// cukup diberi tahu satu kalimat aturannya. Nol juga masuk sini, karena nol di bawah batas minimal.
func parseTopupAmount(s string) (domain.Money, error) {
	amount, err := domain.ParseMoney(s)
	if err != nil {
		return 0, err
	}
	if amount%100 != 0 || amount < minTopupAmount || amount > maxTopupAmount {
		return 0, domain.ErrInvalidTopupAmount
	}
	return amount, nil
}

// SimulatedTopupInput adalah permintaan top-up simulasi dari handler. Amount masih berupa teks
// dari client, mis. "50000"; Service yang membacanya menjadi Money.
type SimulatedTopupInput struct {
	// UserID selalu dari access token, bukan dari body request.
	UserID uuid.UUID
	Amount string
	// ReferenceID dari middleware Idempotency (middleware.ReferenceIDFrom).
	ReferenceID uuid.UUID
}

// SimulatedTopup menambah saldo wallet milik in.UserID tanpa pembayaran (jalur cadangan demo).
// Nominal diperiksa lewat parseTopupAmount sebelum transaction dan lock di database dibuka.
// Error:
//   - domain.ErrInvalidMoney: Amount bukan nominal rupiah yang sah.
//   - domain.ErrInvalidTopupAmount: Amount bukan rupiah utuh, atau di luar batas top-up.
//   - error dari repository diteruskan apa adanya (lihat domain.WalletRepository.SimulatedTopup).
func (s *Service) SimulatedTopup(ctx context.Context, in SimulatedTopupInput) (domain.SimulatedTopup, error) {
	if in.ReferenceID == uuid.Nil {
		return domain.SimulatedTopup{}, errMissingReference
	}
	amount, err := parseTopupAmount(in.Amount)
	if err != nil {
		return domain.SimulatedTopup{}, err
	}

	return s.wallets.SimulatedTopup(ctx, domain.SimulatedTopupRequest{
		UserID:      in.UserID,
		Amount:      amount,
		ReferenceID: in.ReferenceID,
	})
}
