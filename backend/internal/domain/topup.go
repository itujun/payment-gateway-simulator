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
	// TopupFailed: sesi pembayaran gagal dibuat di Midtrans, atau Midtrans menyatakan
	// pembayarannya ditolak, dibatalkan, atau gagal. Tidak ada uang yang masuk.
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

	// MarkTopupFailed menandai top-up id gagal: sesi Snap tidak bisa dibuat, atau Midtrans
	// menyatakan pembayarannya gagal. ErrTopupNotPending bila top-up tidak ada atau statusnya
	// sudah bukan pending.
	MarkTopupFailed(ctx context.Context, id uuid.UUID) error

	// MarkTopupExpired menandai top-up id kedaluwarsa. ErrTopupNotPending bila top-up tidak ada
	// atau statusnya sudah bukan pending.
	MarkTopupExpired(ctx context.Context, id uuid.UUID) error

	// GetTopupByOrderID mengembalikan top-up dengan order ID gateway tersebut, atau
	// ErrTopupNotFound.
	GetTopupByOrderID(ctx context.Context, orderID string) (Topup, error)

	// GetUserTopup mengembalikan top-up id bila wallet-nya milik userID. Top-up yang tidak ada dan
	// top-up milik user lain sama-sama ErrTopupNotFound, supaya ID orang lain tidak bisa ditebak.
	GetUserTopup(ctx context.Context, userID, id uuid.UUID) (Topup, error)

	// CreditTopup menandai top-up id paid dan menambah saldo wallet-nya sebesar nominal top-up,
	// dalam satu transaction dengan satu baris ledger topup (reference_id = id). Pemilik wallet
	// yang sudah nonaktif tetap dikredit: uangnya sudah dibayar di gateway.
	// Error:
	//   - ErrTopupNotPending: top-up tidak ada atau statusnya sudah bukan pending (termasuk sudah
	//     dikredit oleh notifikasi lain); tidak ada yang diubah.
	//   - ErrBalanceLimitExceeded: saldo akan melewati MaxMoney; semuanya dibatalkan, top-up tetap
	//     pending.
	CreditTopup(ctx context.Context, id uuid.UUID) error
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

// PaymentOutcome adalah status pembayaran di gateway, sudah diterjemahkan menjadi arti bagi top-up.
type PaymentOutcome string

// Hasil pembayaran menurut gateway.
const (
	// PaymentPending: belum dibayar, atau pembayaran masih ditinjau gateway.
	PaymentPending PaymentOutcome = "pending"
	// PaymentPaid: sudah dibayar dan final. Hanya hasil ini yang boleh menambah saldo.
	PaymentPaid PaymentOutcome = "paid"
	// PaymentFailed: ditolak, dibatalkan, atau gagal; tidak ada uang yang masuk.
	PaymentFailed PaymentOutcome = "failed"
	// PaymentExpired: batas waktu bayar lewat tanpa pembayaran.
	PaymentExpired PaymentOutcome = "expired"
	// PaymentUnhandled: status di luar siklus top-up (refund, chargeback, otorisasi kartu, atau
	// status yang belum dikenal). Bisa berarti uang berpindah, jadi tidak pernah diterapkan
	// otomatis; pemanggil mencatatnya untuk diperiksa manusia.
	PaymentUnhandled PaymentOutcome = "unhandled"
)

// PaymentStatus adalah status satu pembayaran menurut gateway, diambil langsung dari gateway
// (bukan dari notifikasi), jadi bisa dipercaya untuk mengubah status top-up.
type PaymentStatus struct {
	OrderID string
	Amount  Money
	Outcome PaymentOutcome
	// GatewayStatus adalah status asli dari gateway (mis. "settlement", "refund"), untuk log.
	GatewayStatus string
}

// PaymentGateway adalah gateway pembayaran (Midtrans): membuat sesi pembayaran, memverifikasi
// notifikasinya, dan menjawab status pembayaran.
type PaymentGateway interface {
	// CreatePaymentSession membuat sesi pembayaran untuk req. Semua kegagalan dari sisi gateway
	// (timeout, ditolak, response rusak) dibungkus ErrPaymentGatewayUnavailable.
	CreatePaymentSession(ctx context.Context, req PaymentSessionRequest) (PaymentSession, error)

	// VerifyNotification membaca body notifikasi dan memeriksa signature-nya, tanpa jaringan.
	// ErrInvalidNotification bila body rusak, ErrInvalidNotificationSignature bila palsu.
	VerifyNotification(body []byte) (PaymentNotification, error)

	// GetPaymentStatus menanyakan status pembayaran orderID langsung ke gateway.
	// ErrPaymentNotFound bila gateway tidak mengenalnya, ErrPaymentGatewayUnavailable bila gateway
	// gagal menjawab.
	GetPaymentStatus(ctx context.Context, orderID string) (PaymentStatus, error)
}
