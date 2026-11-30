package payment

import (
	"context"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// CheckoutView adalah isi halaman bayar invoice untuk satu user.
type CheckoutView struct {
	// Invoice berstatus efektif: pending yang sudah lewat batas ditampilkan expired walau scanner
	// (T2.3) belum menandainya, supaya halaman tidak menawarkan tombol bayar yang pasti ditolak.
	Invoice      domain.PaymentRequest
	MerchantName string
	// PaidByMe true bila invoice dibayar oleh user yang membuka halaman, supaya halaman bisa
	// menampilkan "sudah kamu bayar" alih-alih "sudah dibayar orang lain".
	PaidByMe bool
}

// GetCheckout membaca invoice untuk halaman bayar. Siapa pun yang login sebagai user dan memegang
// tautannya boleh membuka: ID invoice UUIDv7 yang tidak bisa ditebak, seperti tautan invoice
// provider pembayaran lain. Hanya membaca, tanpa lock: keputusan bayar diambil ulang oleh
// checkout (T2.4) pada baris yang dikunci.
// Error dari repository diteruskan apa adanya, termasuk domain.ErrPaymentRequestNotFound.
func (s *Service) GetCheckout(ctx context.Context, userID, paymentID uuid.UUID) (CheckoutView, error) {
	found, err := s.payments.GetPaymentRequestForCheckout(ctx, paymentID)
	if err != nil {
		return CheckoutView{}, err
	}
	invoice := found.Invoice
	if invoice.Status == domain.PaymentRequestPending && invoice.IsExpired(s.now()) {
		invoice.Status = domain.PaymentRequestExpired
	}
	return CheckoutView{
		Invoice:      invoice,
		MerchantName: found.MerchantName,
		PaidByMe:     invoice.PaidBy(userID),
	}, nil
}
