// Package refund berisi logika bisnis refund penuh invoice yang sudah dibayar, diajukan merchant
// lewat Payment API atau dashboard (T2.10). Langkah atomiknya (kunci, pindah saldo, ledger, event
// outbox) ada di domain.RefundRepository (T2.11).
package refund

import "github.com/itujun/payment-gateway-simulator/backend/internal/domain"

// Notifier dibunyikan setelah sesuatu terjadi, tanpa menunggu. Di production diisi
// *worker.Signal milik worker pengiriman webhook.
type Notifier interface {
	Notify()
}

// Service menjalankan alur refund.
type Service struct {
	merchants domain.MerchantRepository
	refunds   domain.RefundRepository
	// processed dibunyikan setelah refund tercatat (succeeded atau failed), supaya worker
	// langsung mengirim event refund.* yang baru COMMIT. Nil = tidak ada.
	processed Notifier
}

// NewService membuat Service. Di production, merchants diisi *postgres.MerchantRepository,
// refunds diisi *postgres.RefundRepository, dan processed diisi signal worker webhook yang sama
// dengan checkout.
func NewService(merchants domain.MerchantRepository, refunds domain.RefundRepository, processed Notifier) *Service {
	return &Service{merchants: merchants, refunds: refunds, processed: processed}
}
