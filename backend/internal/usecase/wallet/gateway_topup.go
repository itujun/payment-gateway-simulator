package wallet

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

const (
	// TopupExpiry adalah masa berlaku sesi pembayaran Midtrans. Setelahnya Midtrans mengirim
	// notifikasi expire, jadi top-up pending tidak menggantung (angka sama dengan PaySim).
	TopupExpiry = 60 * time.Minute

	// markFailedTimeout membatasi penandaan top-up failed setelah gateway gagal. Ctx-nya terpisah
	// dari request, supaya tetap tercatat walau client sudah pergi.
	markFailedTimeout = 5 * time.Second
)

// TopupService membuat top-up lewat gateway pembayaran (Midtrans Snap). Terpisah dari Service
// karena dependency-nya berbeda, dan hanya dirakit bila top-up Midtrans menyala.
type TopupService struct {
	wallets domain.WalletRepository
	topups  domain.TopupRepository
	gateway domain.PaymentGateway
}

// NewTopupService membuat TopupService. Di production: *postgres.WalletRepository,
// *postgres.TopupRepository, dan *midtrans.Client.
func NewTopupService(wallets domain.WalletRepository, topups domain.TopupRepository, gateway domain.PaymentGateway) *TopupService {
	return &TopupService{wallets: wallets, topups: topups, gateway: gateway}
}

// TopupInput adalah permintaan top-up dari handler. Amount masih teks dari client, mis. "50000".
type TopupInput struct {
	// UserID selalu dari access token, bukan dari body request.
	UserID uuid.UUID
	Amount string
}

// TopupResult adalah top-up pending beserta sesi pembayarannya.
type TopupResult struct {
	Topup   domain.Topup
	Session domain.PaymentSession
	// ExpiresAt adalah batas bayar di halaman Midtrans, sama dengan yang dikirim ke Midtrans.
	ExpiresAt time.Time
}

// CreateTopup membuat top-up pending lalu sesi pembayaran Snap. Saldo TIDAK berubah di sini:
// wallet baru dikredit setelah notifikasi Midtrans terverifikasi (T1.14, T1.15).
//
// Urutan:
//  1. Nominal diperiksa dengan aturan yang sama dengan top-up simulasi (parseTopupAmount).
//  2. Wallet dan status akun dibaca (access token masih sah sampai 15 menit setelah akun
//     dinonaktifkan).
//  3. Baris topups pending disimpan DULU, supaya notifikasi apa pun selalu menemukan order_id-nya.
//  4. Snap dipanggil di luar transaction: tidak ada koneksi atau lock database yang tertahan
//     selama menunggu Midtrans.
//  5. Sesi Snap disimpan ke baris itu.
//
// Gateway gagal (termasuk ctx client yang batal) → top-up ditandai failed, karena client tidak
// menerima link sehingga tidak ada yang bisa membayarnya. Tanpa Idempotency-Key: tidak ada saldo
// yang berpindah, jadi retry paling buruk hanya membuat top-up pending baru.
//
// Error:
//   - domain.ErrInvalidMoney, domain.ErrInvalidTopupAmount: nominal ditolak sebelum database.
//   - domain.ErrWalletNotFound, domain.ErrUserInactive: dari repository wallet.
//   - domain.ErrPaymentGatewayUnavailable: Midtrans gagal; baris top-up sudah ditandai failed.
//   - error lain dari repository atau ctx diteruskan.
func (s *TopupService) CreateTopup(ctx context.Context, in TopupInput) (TopupResult, error) {
	amount, err := parseTopupAmount(in.Amount)
	if err != nil {
		return TopupResult{}, err
	}
	w, err := s.wallets.GetWalletByUserID(ctx, in.UserID)
	if err != nil {
		return TopupResult{}, err
	}
	topup, err := s.topups.CreateTopup(ctx, w.ID, amount)
	if err != nil {
		return TopupResult{}, err
	}

	startTime := paymentStartTime(topup)
	session, err := s.gateway.CreatePaymentSession(ctx, domain.PaymentSessionRequest{
		OrderID:   topup.OrderID,
		Amount:    topup.Amount,
		StartTime: startTime,
		Expiry:    TopupExpiry,
	})
	if err != nil {
		return TopupResult{}, s.markFailed(ctx, topup.ID, err)
	}

	// Gagal di sini (database putus) → baris tetap pending tanpa sesi. Client tidak menerima link,
	// jadi tidak ada pembayaran yang bisa masuk, dan cukup mengulang top-up.
	if err := s.topups.AttachPaymentSession(ctx, topup.ID, session); err != nil {
		return TopupResult{}, err
	}
	topup.SnapToken, topup.RedirectURL = &session.Token, &session.RedirectURL
	return TopupResult{Topup: topup, Session: session, ExpiresAt: startTime.Add(TopupExpiry)}, nil
}

// GetTopup mengembalikan status top-up milik userID untuk halaman status frontend. Session sengaja
// kosong: link pembayaran hanya diberikan sekali saat top-up dibuat, endpoint ini untuk memantau.
//
// Error:
//   - domain.ErrTopupNotFound: top-up tidak ada atau milik user lain (tidak dibedakan).
//   - error lain dari repository diteruskan.
func (s *TopupService) GetTopup(ctx context.Context, userID, topupID uuid.UUID) (TopupResult, error) {
	topup, err := s.topups.GetUserTopup(ctx, userID, topupID)
	if err != nil {
		return TopupResult{}, err
	}
	return TopupResult{Topup: topup, ExpiresAt: paymentStartTime(topup).Add(TopupExpiry)}, nil
}

// paymentStartTime adalah start_time yang dikirim ke Snap. Snap hanya membaca sampai detik, jadi
// dipotong di sini supaya batas bayar di response sama persis dengan yang dihitung Midtrans,
// bukan lebih lambat beberapa ratus milidetik. Dipakai saat membuat dan saat membaca status.
func paymentStartTime(t domain.Topup) time.Time {
	return t.CreatedAt.Truncate(time.Second)
}

// markFailed menandai top-up failed setelah gateway gagal, lalu mengembalikan gatewayErr. Bila
// penandaan juga gagal, kedua error digabung supaya keduanya terlihat di log.
func (s *TopupService) markFailed(ctx context.Context, id uuid.UUID, gatewayErr error) error {
	// WithoutCancel: ctx request bisa sudah batal (client menutup tab), tapi catatan di database
	// tetap harus ditulis. Timeout sendiri supaya database yang macet tidak menahan request.
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), markFailedTimeout)
	defer cancel()
	if err := s.topups.MarkTopupFailed(markCtx, id); err != nil {
		return errors.Join(gatewayErr, fmt.Errorf("wallet: mark topup %s failed: %w", id, err))
	}
	return gatewayErr
}
