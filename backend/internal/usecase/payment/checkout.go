package payment

import (
	"context"
	"errors"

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

// errMissingReference berarti Checkout dipanggil tanpa ReferenceID. Itu bug penyusunan route
// (middleware Idempotency tidak terpasang), bukan kesalahan client: tanpa pengecekan ini semua
// pembayaran berbagi uuid.Nil, dan pembayaran kedua ditolak sebagai reference yang terpakai.
var errMissingReference = errors.New("payment: missing reference ID")

// CheckoutInput adalah permintaan membayar invoice PaymentID dengan wallet milik UserID.
type CheckoutInput struct {
	// UserID dari access token, bukan dari body request.
	UserID    uuid.UUID
	PaymentID uuid.UUID
	// ReferenceID dari middleware Idempotency (UUIDv5 user + endpoint + Idempotency-Key).
	ReferenceID uuid.UUID
}

// Checkout membayar invoice dengan saldo wallet. Semua aturan (status, batas bayar, saldo, akun
// aktif di kedua pihak) diperiksa repository pada baris yang terkunci, jadi usecase hanya mengisi
// jam: batas bayar dibandingkan dengan s.now(), jam yang sama dengan scanner auto-expire dan
// halaman bayar. Error repository diteruskan apa adanya (lihat domain.PaymentRequestRepository).
//
// Setelah berhasil, cfg.Paid dibunyikan. Event sudah tersimpan di outbox bersama pembayaran, jadi
// bunyi ini hanya mempercepat pengiriman; bila terlewat, putaran worker berikutnya tetap
// mengirimnya. Retry yang menerima struk lama juga membunyikannya, dan itu tidak apa-apa.
func (s *Service) Checkout(ctx context.Context, in CheckoutInput) (domain.Checkout, error) {
	if in.ReferenceID == uuid.Nil {
		return domain.Checkout{}, errMissingReference
	}
	result, err := s.payments.Checkout(ctx, domain.CheckoutRequest{
		PaymentRequestID: in.PaymentID,
		UserID:           in.UserID,
		ReferenceID:      in.ReferenceID,
		Now:              s.now(),
	})
	if err != nil {
		return domain.Checkout{}, err
	}
	if s.cfg.Paid != nil {
		s.cfg.Paid.Notify()
	}
	return result, nil
}
