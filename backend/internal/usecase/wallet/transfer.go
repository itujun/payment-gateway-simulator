package wallet

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// errMissingReference berarti transfer dipanggil tanpa ReferenceID. Itu bug penyusunan route
// (middleware Idempotency tidak terpasang), bukan kesalahan client, jadi handler menjawab 500.
var errMissingReference = errors.New("wallet: transfer without reference ID")

// TransferInput adalah permintaan transfer dari handler. Amount masih berupa teks dari client,
// mis. "50000.50"; Service yang membacanya menjadi Money.
type TransferInput struct {
	// SenderUserID selalu dari access token, bukan dari body request.
	SenderUserID      uuid.UUID
	RecipientWalletID uuid.UUID
	Amount            string
	// ReferenceID dari middleware Idempotency (middleware.ReferenceIDFrom).
	ReferenceID uuid.UUID
}

// Transfer memindahkan saldo dari wallet milik in.SenderUserID ke in.RecipientWalletID.
// Nominal dibaca lewat domain.ParseMoney (tanpa float) dan harus lebih dari nol. Input yang
// pasti ditolak berhenti di sini, sebelum transaction dan lock di database dibuka.
// Error:
//   - domain.ErrInvalidMoney: Amount bukan nominal rupiah yang sah.
//   - domain.ErrInvalidAmount: Amount nol.
//   - error dari repository diteruskan apa adanya (lihat domain.WalletRepository.Transfer).
func (s *Service) Transfer(ctx context.Context, in TransferInput) (domain.Transfer, error) {
	// Tanpa pengecekan ini, semua transfer akan memakai uuid.Nil yang sama: transfer kedua
	// dianggap retry transfer pertama, sehingga uangnya tidak pernah terkirim.
	if in.ReferenceID == uuid.Nil {
		return domain.Transfer{}, errMissingReference
	}
	amount, err := domain.ParseMoney(in.Amount)
	if err != nil {
		return domain.Transfer{}, err
	}
	if amount == 0 {
		return domain.Transfer{}, domain.ErrInvalidAmount
	}

	return s.wallets.Transfer(ctx, domain.TransferRequest{
		SenderUserID:      in.SenderUserID,
		RecipientWalletID: in.RecipientWalletID,
		Amount:            amount,
		ReferenceID:       in.ReferenceID,
	})
}
