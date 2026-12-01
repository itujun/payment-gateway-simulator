package domain

import (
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
