package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// RefundStatus adalah hasil refund. Nilainya sama dengan CHECK kolom refunds.status. Tidak ada
// pending: refund diproses sinkron dalam satu transaction (uang hanya berpindah di ledger
// PayWaySim, tanpa bank yang hasilnya datang belakangan), jadi refund langsung tercatat final.
type RefundStatus string

// Status refund.
const (
	// RefundSucceeded: dana invoice sudah pindah dari saldo merchant ke wallet pembayar, dan
	// invoice menjadi refunded.
	RefundSucceeded RefundStatus = "succeeded"
	// RefundFailed: refund dicoba tetapi tidak bisa dijalankan (lihat RefundFailureCode). Tidak ada
	// uang yang berpindah, invoice tetap paid, dan merchant boleh mencoba lagi.
	RefundFailed RefundStatus = "failed"
)

// RefundFailureCode adalah alasan refund gagal saat dijalankan. Nilainya sama dengan CHECK kolom
// refunds.failure_code, dan dikirim ke merchant di response dan webhook refund.failed.
type RefundFailureCode string

// Alasan refund gagal.
const (
	// RefundInsufficientMerchantBalance: saldo merchant kurang dari amount invoice.
	RefundInsufficientMerchantBalance RefundFailureCode = "insufficient_merchant_balance"
	// RefundWalletBalanceLimit: saldo wallet pembayar akan melewati MaxMoney.
	RefundWalletBalanceLimit RefundFailureCode = "wallet_balance_limit"
)

// Refund adalah satu percobaan refund penuh atas invoice paid, diajukan merchant (PRD US4.1).
// Permintaan yang ditolak sebelum dicoba (mis. invoice belum dibayar) tidak menjadi Refund.
type Refund struct {
	ID               uuid.UUID
	PaymentRequestID uuid.UUID
	MerchantID       uuid.UUID
	// Amount selalu sama dengan amount invoice: refund selalu penuh.
	Amount Money
	Status RefundStatus
	// Reason nil bila merchant tidak mengisinya.
	Reason *string
	// FailureCode terisi tepat untuk RefundFailed (constraint chk_refunds_failure).
	FailureCode *RefundFailureCode
	// ReferenceID menandai satu niat refund (dibuat dari Idempotency-Key). Hanya ada satu refund
	// per ReferenceID, jadi retry yang sama tidak pernah mencoba refund dua kali.
	ReferenceID uuid.UUID
	// CreatedAt sekaligus waktu refund diproses.
	CreatedAt time.Time
}

// RefundRequest adalah perintah me-refund penuh satu invoice milik merchant pemanggil.
type RefundRequest struct {
	PaymentRequestID uuid.UUID
	// MerchantID adalah merchant milik pemanggil (dari API key atau access token), bukan dari body.
	// Invoice merchant lain dijawab seperti invoice yang tidak ada.
	MerchantID uuid.UUID
	// Reason nil bila merchant tidak mengisinya; sudah di-trim dan divalidasi usecase.
	Reason *string
	// ReferenceID menandai satu niat refund (dibuat dari Idempotency-Key), ditulis ke baris refund
	// dan kedua baris ledgernya.
	ReferenceID uuid.UUID
}

// MerchantRefund adalah satu baris riwayat refund di dashboard merchant.
type MerchantRefund struct {
	Refund Refund
	// PaymentDescription adalah deskripsi invoice yang di-refund; nil bila invoice tanpa deskripsi.
	PaymentDescription *string
}

// RefundRepository menyimpan refund.
type RefundRepository interface {
	// RefundPayment mencoba me-refund penuh invoice req.PaymentRequestID dalam satu transaction,
	// lalu mencatat hasilnya sebagai Refund bersama event webhook-nya di outbox:
	//   - succeeded: saldo merchant berkurang, wallet pembayar bertambah, dua baris ledger
	//     (refund_out dan refund_in), invoice menjadi refunded, event refund.succeeded.
	//   - failed: tidak ada uang yang berpindah, invoice tetap paid, event refund.failed.
	// Refund dengan ReferenceID yang sudah tercatat untuk invoice yang sama dikembalikan apa
	// adanya, tanpa mencoba lagi dan tanpa event baru.
	// Error (tanpa refund yang tercatat):
	//   - ErrPaymentRequestNotFound: invoice tidak ada, atau milik merchant lain.
	//   - ErrReferenceReused: ReferenceID sudah tercatat untuk invoice lain.
	//   - ErrPaymentRequestAlreadyRefunded: invoice sudah di-refund.
	//   - ErrPaymentRequestNotRefundable: invoice belum dibayar (pending atau expired).
	//   - ErrMerchantInactive: akun merchant sudah dinonaktifkan.
	RefundPayment(ctx context.Context, req RefundRequest) (Refund, error)

	// ListMerchantRefunds membaca satu halaman refund milik merchantID, succeeded dan failed, terbaru
	// lebih dulu (created_at lalu id, menurun), beserta deskripsi invoice masing-masing. Tanpa lock.
	ListMerchantRefunds(ctx context.Context, merchantID uuid.UUID, page PageFilter) ([]MerchantRefund, error)
}
