// Package payment berisi logika bisnis payment request (invoice) merchant: create (T2.2),
// scanner auto-expire (T2.3), halaman bayar (T2.14), dan checkout (T2.4).
package payment

import (
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
)

// Notifier dibunyikan setelah sesuatu terjadi, tanpa menunggu. Di production diisi
// *worker.Signal milik worker pengiriman webhook.
type Notifier interface {
	Notify()
}

// Config adalah pengaturan Service yang berbeda per lingkungan.
type Config struct {
	// Callback adalah aturan callback_url: https wajib di production, localhost dan IP privat
	// hanya boleh bila WEBHOOK_ALLOW_PRIVATE_TARGETS menyala (development).
	Callback callbackurl.Policy
	// Paid dibunyikan setelah checkout berhasil, supaya worker langsung mengirim event
	// payment.succeeded yang baru COMMIT tanpa menunggu putaran berikutnya. Nil = tidak ada.
	Paid Notifier
}

// Service menjalankan alur payment request.
type Service struct {
	merchants domain.MerchantRepository
	payments  domain.PaymentRequestRepository
	cfg       Config
	// now adalah jam Service; test menggantinya supaya waktu bisa ditentukan.
	now func() time.Time
}

// NewService membuat Service. Di production, merchants diisi *postgres.MerchantRepository dan
// payments diisi *postgres.PaymentRequestRepository.
func NewService(merchants domain.MerchantRepository, payments domain.PaymentRequestRepository, cfg Config) *Service {
	return &Service{merchants: merchants, payments: payments, cfg: cfg, now: time.Now}
}
