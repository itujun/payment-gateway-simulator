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
}
