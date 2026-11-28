package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// SimulatedTopupRequest adalah perintah menambah saldo wallet user tanpa pembayaran (top-up simulasi).
// Ini jalur cadangan demo bila Midtrans Sandbox bermasalah, hanya ada bila ENABLE_SIMULATED_TOPUP=true.
type SimulatedTopupRequest struct {
	// UserID selalu dari access token, jadi user hanya bisa mengisi wallet-nya sendiri.
	UserID uuid.UUID
	Amount Money
	// ReferenceID menandai satu niat top-up (dibuat dari Idempotency-Key). Top-up dengan
	// ReferenceID yang sama tidak pernah menambah saldo dua kali.
	ReferenceID uuid.UUID
}

// SimulatedTopup adalah top-up simulasi yang sudah tercatat di ledger (jenis topup_simulated).
type SimulatedTopup struct {
	ReferenceID  uuid.UUID
	WalletID     uuid.UUID
	Amount       Money
	BalanceAfter Money
	CreatedAt    time.Time
}

// TopupStatus adalah status top-up lewat Midtrans. Hanya pending yang bisa berubah; paid, failed,
// dan expired sudah final.
type TopupStatus string

// Status top-up. Nilainya sama dengan CHECK kolom topups.status.
const (
	// TopupPending: menunggu pembayaran di halaman Midtrans.
	TopupPending TopupStatus = "pending"
	// TopupPaid: pembayaran terverifikasi dan saldo sudah bertambah.
	TopupPaid TopupStatus = "paid"
	// TopupFailed: sesi pembayaran gagal dibuat di Midtrans, jadi top-up tidak bisa dibayar.
	TopupFailed TopupStatus = "failed"
	// TopupExpired: batas waktu bayar lewat tanpa pembayaran.
	TopupExpired TopupStatus = "expired"
)

// Topup adalah top-up saldo lewat Midtrans Snap. Saldo wallet tidak berubah saat Topup dibuat;
// saldo baru bertambah setelah notifikasi Midtrans terverifikasi.
type Topup struct {
	ID       uuid.UUID
	WalletID uuid.UUID
	// OrderID dikirim ke Midtrans dan dipakai mencocokkan notifikasinya. Sama dengan ID.String().
	OrderID string
	Amount  Money
	Status  TopupStatus
	// SnapToken dan RedirectURL nil sampai sesi pembayaran Snap berhasil dibuat.
	SnapToken   *string
	RedirectURL *string
	// PaidAt nil kecuali Status TopupPaid.
	PaidAt    *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// PaymentSession adalah sesi pembayaran Snap untuk satu top-up.
type PaymentSession struct {
	// Token dipakai popup snap.js; RedirectURL membuka halaman pembayaran Midtrans.
	Token       string
	RedirectURL string
}

// TopupRepository menyimpan top-up lewat Midtrans.
type TopupRepository interface {
	// CreateTopup mencatat top-up pending sebesar amount untuk walletID, sebelum Midtrans
	// dipanggil, supaya notifikasi apa pun selalu menemukan barisnya. Saldo tidak berubah.
	CreateTopup(ctx context.Context, walletID uuid.UUID, amount Money) (Topup, error)

	// AttachPaymentSession menyimpan sesi Snap ke top-up id. ErrTopupNotPending bila top-up
	// tidak ada atau statusnya sudah bukan pending.
	AttachPaymentSession(ctx context.Context, id uuid.UUID, session PaymentSession) error

	// MarkTopupFailed menandai top-up id gagal karena sesi Snap tidak bisa dibuat.
	// ErrTopupNotPending bila top-up tidak ada atau statusnya sudah bukan pending.
	MarkTopupFailed(ctx context.Context, id uuid.UUID) error
}

// PaymentSessionRequest adalah permintaan membuat sesi pembayaran untuk satu top-up.
type PaymentSessionRequest struct {
	OrderID string
	// Amount wajib rupiah utuh: gateway (Midtrans) tidak menerima sen untuk IDR.
	Amount Money
	// StartTime dan Expiry menentukan batas bayar: StartTime + Expiry. Expiry dalam menit utuh.
	StartTime time.Time
	Expiry    time.Duration
}

// PaymentNotification adalah notifikasi gateway yang signature-nya sudah terverifikasi.
// Isinya sengaja hanya order ID: notifikasi cuma pemicu, sedangkan status dan nominal selalu
// ditanyakan ulang ke gateway, karena notifikasi lama yang sah bisa dikirim ulang kapan saja.
type PaymentNotification struct {
	OrderID string
}

// PaymentGateway membuat sesi pembayaran di gateway pembayaran (Midtrans Snap).
type PaymentGateway interface {
	// CreatePaymentSession membuat sesi pembayaran untuk req. Semua kegagalan dari sisi gateway
	// (timeout, ditolak, response rusak) dibungkus ErrPaymentGatewayUnavailable.
	CreatePaymentSession(ctx context.Context, req PaymentSessionRequest) (PaymentSession, error)
}
