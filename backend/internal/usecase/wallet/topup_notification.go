package wallet

import (
	"context"
	"errors"
	"fmt"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// ErrPaymentAnomaly berarti status dari gateway tidak bisa diterapkan ke top-up apa adanya:
// nominal berbeda, top-up sudah final dengan status lain, status di luar siklus top-up (refund,
// chargeback), atau saldo akan melewati batas maksimum. Mengulang notifikasi tidak mengubah
// hasilnya, jadi pemanggil menjawab sukses ke gateway dan mencatat error untuk diperiksa manusia.
var ErrPaymentAnomaly = errors.New("payment status cannot be applied to top-up")

// NotificationResult adalah hasil pemrosesan satu notifikasi pembayaran.
type NotificationResult struct {
	// Topup adalah top-up seperti sebelum notifikasi ini diproses. Terisi begitu top-up
	// ditemukan, juga bila langkah sesudahnya gagal, supaya pemanggil bisa mencatat order-nya.
	Topup domain.Topup
	// Status adalah status pembayaran menurut gateway (bukan isi notifikasi).
	Status domain.PaymentStatus
	// Applied true bila status top-up berubah karena notifikasi ini; false untuk notifikasi
	// ganda, status yang masih pending, atau notifikasi lain yang lebih dulu mengubahnya.
	Applied bool
}

// targetStatus adalah status top-up yang sesuai dengan hasil pembayaran dari gateway.
var targetStatus = map[domain.PaymentOutcome]domain.TopupStatus{
	domain.PaymentPending: domain.TopupPending,
	domain.PaymentPaid:    domain.TopupPaid,
	domain.PaymentFailed:  domain.TopupFailed,
	domain.PaymentExpired: domain.TopupExpired,
}

// HandleNotification memproses notifikasi pembayaran dari gateway (Midtrans). Notifikasi hanya
// pemicu: isinya tidak dipakai selain order ID, karena notifikasi lama yang sah bisa dikirim
// ulang kapan saja.
//
// Urutan:
//  1. Signature diperiksa (VerifyNotification), tanpa menyentuh database.
//  2. Top-up dicari dari order ID; order yang tidak dikenal berhenti di sini tanpa memanggil
//     gateway.
//  3. Status ditanyakan langsung ke gateway (GetPaymentStatus).
//  4. Status itu diterapkan bila masuk akal: nominal harus sama, dan hanya top-up pending yang
//     boleh berubah. Status yang sudah sama = notifikasi ganda, tidak diubah apa pun. Paid
//     menambah saldo (CreditTopup) di transaction yang sama dengan perubahan status.
//
// Error:
//   - domain.ErrInvalidNotification, domain.ErrInvalidNotificationSignature: dari gateway.
//   - domain.ErrTopupNotFound: order ID tidak dikenal.
//   - domain.ErrPaymentNotFound, domain.ErrPaymentGatewayUnavailable: dari gateway.
//   - ErrPaymentAnomaly: status tidak bisa diterapkan; tidak ada yang diubah.
//   - error lain dari repository atau ctx diteruskan.
func (s *TopupService) HandleNotification(ctx context.Context, body []byte) (NotificationResult, error) {
	n, err := s.gateway.VerifyNotification(body)
	if err != nil {
		return NotificationResult{}, err
	}
	topup, err := s.topups.GetTopupByOrderID(ctx, n.OrderID)
	if err != nil {
		return NotificationResult{}, err
	}
	status, err := s.gateway.GetPaymentStatus(ctx, n.OrderID)
	if err != nil {
		return NotificationResult{Topup: topup}, err
	}
	result := NotificationResult{Topup: topup, Status: status}

	target, known := targetStatus[status.Outcome]
	switch {
	case !known:
		return result, fmt.Errorf("%w: order %s has gateway status %q", ErrPaymentAnomaly, topup.OrderID, status.GatewayStatus)
	case status.Amount != topup.Amount:
		return result, fmt.Errorf("%w: order %s amount is %s at gateway, %s in top-up",
			ErrPaymentAnomaly, topup.OrderID, status.Amount, topup.Amount)
	case topup.Status == target:
		return result, nil // notifikasi ganda, atau pembayaran masih pending
	case topup.Status != domain.TopupPending:
		return result, fmt.Errorf("%w: order %s is %s, gateway status %q",
			ErrPaymentAnomaly, topup.OrderID, topup.Status, status.GatewayStatus)
	}

	switch target {
	case domain.TopupFailed:
		err = s.topups.MarkTopupFailed(ctx, topup.ID)
	case domain.TopupExpired:
		err = s.topups.MarkTopupExpired(ctx, topup.ID)
	default: // domain.TopupPaid
		err = s.topups.CreditTopup(ctx, topup.ID)
	}
	// Notifikasi lain sempat mengubah baris ini lebih dulu (UPDATE bersyarat atau lock baris):
	// bukan kegagalan, karena status final sudah tercatat. Untuk paid, saldo sudah dikredit sekali.
	if errors.Is(err, domain.ErrTopupNotPending) {
		return result, nil
	}
	// Uang sudah dibayar tapi tidak muat di wallet: top-up tetap pending, dan manusia yang memutuskan.
	if errors.Is(err, domain.ErrBalanceLimitExceeded) {
		return result, fmt.Errorf("%w: order %s: %w", ErrPaymentAnomaly, topup.OrderID, err)
	}
	if err != nil {
		return result, err
	}
	result.Applied = true
	return result, nil
}
