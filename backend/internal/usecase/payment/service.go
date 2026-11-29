// Package payment berisi logika bisnis payment request (invoice) merchant: create (T2.2), lalu
// checkout (T2.4).
package payment

import (
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Config adalah pengaturan Service yang berbeda per lingkungan.
type Config struct {
	// RequireHTTPSCallback mewajibkan callback_url https. Di production diisi cfg.IsProduction().
	RequireHTTPSCallback bool
}

// Service menjalankan alur payment request.
type Service struct {
	merchants domain.MerchantRepository
	payments  domain.PaymentRequestRepository
	cfg       Config
}

// NewService membuat Service. Di production, merchants diisi *postgres.MerchantRepository dan
// payments diisi *postgres.PaymentRequestRepository.
func NewService(merchants domain.MerchantRepository, payments domain.PaymentRequestRepository, cfg Config) *Service {
	return &Service{merchants: merchants, payments: payments, cfg: cfg}
}
