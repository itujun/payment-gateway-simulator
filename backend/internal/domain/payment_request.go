package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// PaymentRequestStatus adalah status payment request (invoice). Nilainya sama dengan CHECK kolom
// payment_requests.status. Hanya pending yang bisa dibayar; expired dan refunded sudah final.
type PaymentRequestStatus string

// Status payment request.
const (
	// PaymentRequestPending: menunggu dibayar user.
	PaymentRequestPending PaymentRequestStatus = "pending"
	// PaymentRequestPaid: sudah dibayar dengan saldo wallet dan saldo merchant sudah bertambah.
	// Masih bisa berubah sekali lagi menjadi refunded.
	PaymentRequestPaid PaymentRequestStatus = "paid"
	// PaymentRequestExpired: batas waktu bayar lewat tanpa pembayaran.
	PaymentRequestExpired PaymentRequestStatus = "expired"
	// PaymentRequestRefunded: pernah paid, lalu dananya dikembalikan penuh ke wallet pembayar.
	PaymentRequestRefunded PaymentRequestStatus = "refunded"
)

// PaymentRequest adalah invoice yang dibuat merchant dan dibayar user dengan saldo wallet.
type PaymentRequest struct {
	ID         uuid.UUID
	MerchantID uuid.UUID
	Amount     Money
	// Description nil bila merchant tidak mengisinya.
	Description *string
	// CallbackURL adalah tujuan webhook invoice ini, disalin saat invoice dibuat.
	CallbackURL string
	Status      PaymentRequestStatus
	// PaidByUserID dan PaidAt nil sampai invoice dibayar, dan tetap terisi setelah refunded.
	PaidByUserID *uuid.UUID
	PaidAt       *time.Time
	// ExpiresAt adalah batas bayar: invoice hanya bisa dibayar sebelum waktu ini.
	ExpiresAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// IsExpired melaporkan apakah invoice sudah tidak bisa dibayar karena waktunya habis: statusnya
// expired, atau masih pending tetapi now sudah mencapai ExpiresAt. Scanner auto-expire (T2.3)
// berjalan berkala dan bisa terlambat, jadi checkout tidak boleh hanya membaca Status.
func (p PaymentRequest) IsExpired(now time.Time) bool {
	return p.Status == PaymentRequestExpired ||
		(p.Status == PaymentRequestPending && !now.Before(p.ExpiresAt))
}

// StatusAt adalah status invoice yang berlaku pada now: pending yang sudah lewat batas dilaporkan
// expired walau scanner auto-expire (T2.3) belum menandainya, supaya halaman bayar dan dashboard
// merchant tidak menampilkan invoice yang pasti ditolak checkout sebagai masih bisa dibayar.
func (p PaymentRequest) StatusAt(now time.Time) PaymentRequestStatus {
	if p.IsExpired(now) {
		return PaymentRequestExpired
	}
	return p.Status
}

// PaidBy melaporkan apakah invoice pernah dibayar oleh userID. Tetap true setelah refunded,
// karena pembayarnya tidak berubah.
func (p PaymentRequest) PaidBy(userID uuid.UUID) bool {
	return p.PaidByUserID != nil && *p.PaidByUserID == userID
}

// CheckoutInvoice adalah invoice beserta nama bisnis merchant-nya, untuk halaman bayar.
type CheckoutInvoice struct {
	Invoice      PaymentRequest
	MerchantName string
}

// CheckoutRequest adalah perintah membayar satu invoice dengan saldo wallet user.
type CheckoutRequest struct {
	PaymentRequestID uuid.UUID
	// UserID selalu dari access token: user hanya bisa membayar dengan wallet-nya sendiri.
	UserID uuid.UUID
	// ReferenceID menandai satu niat bayar (dibuat dari Idempotency-Key) dan ditulis ke kedua baris
	// ledger pembayaran.
	ReferenceID uuid.UUID
	// Now adalah waktu pembanding batas bayar (IsExpired), dari jam usecase yang sama dengan
	// scanner auto-expire.
	Now time.Time
}

// Checkout adalah pembayaran invoice yang sudah tercatat: saldo wallet sudah berkurang dan saldo
// merchant sudah bertambah sebesar Invoice.Amount.
type Checkout struct {
	// Invoice berstatus paid, dengan PaidByUserID dan PaidAt terisi.
	Invoice     PaymentRequest
	ReferenceID uuid.UUID
	WalletID    uuid.UUID
	// BalanceAfter adalah saldo wallet pembayar setelah membayar. Saldo merchant tidak pernah
	// dikembalikan ke pembayar.
	BalanceAfter Money
}

// PaymentRequestDraft adalah isi invoice baru yang sudah divalidasi usecase. ID, status pending,
// dan waktu dibuat diisi database.
type PaymentRequestDraft struct {
	MerchantID uuid.UUID
	Amount     Money
	// Description nil bila merchant tidak mengisinya.
	Description *string
	// CallbackURL sudah diputuskan usecase: dari request, atau default merchant.
	CallbackURL string
	// TTL adalah masa berlaku invoice dalam detik penuh, dihitung dari waktu invoice dibuat.
	TTL time.Duration
}

// MerchantPaymentRequest adalah satu baris daftar invoice di dashboard merchant.
type MerchantPaymentRequest struct {
	// Invoice berstatus apa adanya dari database (pending yang lewat batas belum tentu expired).
	Invoice PaymentRequest
	// LatestWebhook adalah event webhook terbaru invoice ini (mis. refund.succeeded setelah
	// payment.succeeded); nil bila belum ada event, yaitu invoice yang belum pernah dibayar.
	LatestWebhook *WebhookSummary
}

// PaymentRequestRepository menyimpan payment request (invoice).
type PaymentRequestRepository interface {
	// CreatePaymentRequest mencatat invoice pending baru dari draft. Saldo siapa pun tidak berubah.
	CreatePaymentRequest(ctx context.Context, draft PaymentRequestDraft) (PaymentRequest, error)
	// ExpireDuePaymentRequests menandai expired paling banyak limit invoice pending yang sudah
	// kedaluwarsa pada now (aturan IsExpired), paling lama dulu, dan mengembalikan jumlahnya.
	// Invoice yang sedang dikunci transaction lain dilewati, bukan ditunggu.
	ExpireDuePaymentRequests(ctx context.Context, now time.Time, limit int) (int, error)
	// GetPaymentRequestForCheckout membaca invoice beserta nama merchant-nya tanpa lock, apa
	// adanya (status pending yang sudah lewat batas tidak diubah). ErrPaymentRequestNotFound bila
	// tidak ada.
	GetPaymentRequestForCheckout(ctx context.Context, id uuid.UUID) (CheckoutInvoice, error)
	// ListMerchantPaymentRequests membaca satu halaman invoice milik merchantID, terbaru lebih dulu
	// (created_at lalu id, menurun), beserta event webhook terbaru masing-masing. Tanpa lock.
	ListMerchantPaymentRequests(ctx context.Context, merchantID uuid.UUID, page PageFilter) ([]MerchantPaymentRequest, error)

	// Checkout membayar invoice req.PaymentRequestID dengan wallet milik req.UserID dalam satu
	// transaction: saldo wallet berkurang, saldo merchant bertambah, dua baris ledger (payment_out
	// dan payment_in) dicatat, invoice menjadi paid, dan event webhook payment.succeeded masuk
	// outbox. Invoice yang sudah paid oleh user yang sama dikembalikan apa adanya tanpa memindahkan
	// uang atau menulis event lagi, walau ReferenceID-nya berbeda.
	// Error yang mungkin:
	//   - ErrPaymentRequestNotFound: invoice tidak ada.
	//   - ErrPaymentRequestAlreadyPaid: invoice sudah dibayar user lain, atau sudah di-refund.
	//   - ErrPaymentRequestExpired: batas bayar sudah lewat pada req.Now.
	//   - ErrWalletNotFound: akun tidak punya wallet.
	//   - ErrUserInactive: akun pembayar sudah dinonaktifkan.
	//   - ErrMerchantInactive: akun pemilik merchant sudah dinonaktifkan.
	//   - ErrInsufficientBalance, ErrBalanceLimitExceeded: dari Debit dan Credit.
	//   - ErrReferenceReused: ReferenceID sudah tercatat untuk operasi lain.
	Checkout(ctx context.Context, req CheckoutRequest) (Checkout, error)
}
