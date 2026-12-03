package domain

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// WebhookEventType adalah jenis event webhook ke merchant. Nilainya sama dengan CHECK kolom
// webhook_logs.event_type, dan juga dikirim ke merchant sebagai field "type".
type WebhookEventType string

// Jenis event webhook.
const (
	// WebhookPaymentSucceeded: invoice dibayar user; saldo merchant sudah bertambah.
	WebhookPaymentSucceeded WebhookEventType = "payment.succeeded"
	// WebhookRefundSucceeded: dana invoice sudah dikembalikan ke wallet pembayar.
	WebhookRefundSucceeded WebhookEventType = "refund.succeeded"
	// WebhookRefundFailed: refund ditolak, mis. saldo merchant tidak cukup.
	WebhookRefundFailed WebhookEventType = "refund.failed"
)

// WebhookStatus adalah status pengiriman event. Nilainya sama dengan CHECK kolom
// webhook_logs.status.
type WebhookStatus string

// Status pengiriman webhook.
const (
	// WebhookPending: belum pernah dikirim.
	WebhookPending WebhookStatus = "pending"
	// WebhookRetrying: percobaan terakhir gagal, dijadwalkan ulang di NextRetryAt.
	WebhookRetrying WebhookStatus = "retrying"
	// WebhookDelivered: merchant menjawab 2xx. Final.
	WebhookDelivered WebhookStatus = "delivered"
	// WebhookFailed: gagal permanen atau percobaan habis. Final.
	WebhookFailed WebhookStatus = "failed"
)

// Valid melaporkan apakah s salah satu status pengiriman yang dikenal.
func (s WebhookStatus) Valid() bool {
	switch s {
	case WebhookPending, WebhookRetrying, WebhookDelivered, WebhookFailed:
		return true
	}
	return false
}

// WebhookSummary adalah keadaan pengiriman satu event webhook, untuk ditampilkan di dashboard
// merchant tanpa isi payload-nya.
type WebhookSummary struct {
	EventType WebhookEventType
	Status    WebhookStatus
	// AttemptCount adalah jumlah percobaan kirim sejauh ini; 0 berarti belum pernah dicoba.
	AttemptCount int
}

// ClaimedWebhook adalah event yang sedang dipegang satu worker selama lease-nya.
type ClaimedWebhook struct {
	ID               uuid.UUID
	MerchantID       uuid.UUID
	PaymentRequestID uuid.UUID
	Type             WebhookEventType
	// Data adalah bagian data event (JSON objek). Amplopnya disusun saat dikirim.
	Data      []byte
	TargetURL string
	// AttemptCount sudah termasuk percobaan ini, dan menjadi tokennya saat hasil disimpan.
	AttemptCount int
	CreatedAt    time.Time
	// WebhookSecretEncrypted adalah secret merchant terenkripsi, dibuka tepat sebelum menandatangani.
	WebhookSecretEncrypted string
}

// WebhookAttemptResult adalah hasil satu percobaan kirim untuk event ID pada percobaan ke-AttemptCount.
type WebhookAttemptResult struct {
	ID           uuid.UUID
	AttemptCount int
	// Status adalah retrying, delivered, atau failed.
	Status WebhookStatus
	// NextRetryAt terisi hanya untuk retrying; DeliveredAt hanya untuk delivered.
	NextRetryAt *time.Time
	DeliveredAt *time.Time
	// ResponseStatusCode nil bila merchant tidak menjawab (timeout, koneksi ditolak, alamat diblokir).
	ResponseStatusCode *int
	// LastError adalah ringkasan kegagalan tanpa secret; nil bila terkirim.
	LastError *string
}

// ErrWebhookLeaseLost berarti hasil percobaan tidak disimpan karena event sudah diklaim ulang:
// percobaan ini melewati lease-nya, dan percobaan yang lebih baru yang menentukan.
var ErrWebhookLeaseLost = errors.New("webhook lease lost")

// ErrWebhookTargetInvalid berarti tujuan webhook tidak akan pernah bisa dikirimi: URL rusak, skema
// bukan http/https, atau alamatnya diblokir perlindungan SSRF (localhost, IP privat, metadata
// cloud). Mengulang tidak menolong, jadi pengiriman dianggap gagal permanen tanpa retry (T2.7).
var ErrWebhookTargetInvalid = errors.New("webhook target invalid")

// ErrWebhookNotFound berarti event webhook dengan ID itu tidak ada.
var ErrWebhookNotFound = errors.New("webhook not found")

// ErrWebhookNotRetryable berarti event tidak bisa dikirim ulang manual karena statusnya bukan failed:
// masih menunggu atau sedang dicoba worker (pending/retrying), atau sudah terkirim (delivered).
var ErrWebhookNotRetryable = errors.New("webhook not retryable")

// WebhookRepository adalah outbox webhook dari sisi worker pengiriman. Event ditulis oleh
// transaction pemicunya (mis. Checkout), bukan lewat interface ini.
type WebhookRepository interface {
	// ClaimDueWebhooks mengklaim paling banyak limit event pending/retrying yang jatuh tempo pada
	// now, paling lama dulu. Event yang diklaim tidak jatuh tempo lagi sampai leaseUntil, dan
	// AttemptCount-nya naik satu. Event yang sedang dikunci transaction lain dilewati.
	ClaimDueWebhooks(ctx context.Context, now, leaseUntil time.Time, limit int) ([]ClaimedWebhook, error)
	// SaveWebhookResult menyimpan hasil percobaan, hanya bila event masih pada percobaan
	// r.AttemptCount; selain itu ErrWebhookLeaseLost.
	SaveWebhookResult(ctx context.Context, r WebhookAttemptResult) error
}

// AdminWebhook adalah satu event webhook di daftar admin: keadaan pengirimannya tanpa isi payload,
// beserta nama usaha merchant tujuan supaya admin tidak perlu mencocokkan ID sendiri.
type AdminWebhook struct {
	ID               uuid.UUID
	MerchantID       uuid.UUID
	MerchantName     string
	PaymentRequestID uuid.UUID
	Type             WebhookEventType
	TargetURL        string
	Status           WebhookStatus
	// AttemptCount adalah jumlah percobaan kirim sejauh ini; 0 berarti belum pernah dicoba.
	AttemptCount int
	// NextRetryAt terisi hanya selama pending/retrying: kapan event boleh diambil worker lagi.
	NextRetryAt     *time.Time
	LastAttemptedAt *time.Time
	// ResponseStatusCode nil bila belum dicoba atau merchant tidak menjawab.
	ResponseStatusCode *int
	// LastError adalah ringkasan kegagalan terakhir, tanpa secret; nil bila belum pernah gagal.
	LastError   *string
	DeliveredAt *time.Time
	CreatedAt   time.Time
}

// AdminWebhookFilter memilih event di daftar webhook admin.
type AdminWebhookFilter struct {
	// Status nil berarti semua status.
	Status *WebhookStatus
	// MerchantID nil berarti semua merchant.
	MerchantID *uuid.UUID
	Page       PageFilter
}

// AdminWebhookRepository adalah akses admin ke outbox webhook seluruh merchant.
// Implementasinya *postgres.WebhookRepository.
type AdminWebhookRepository interface {
	// ListAdminWebhooks membaca satu halaman event yang cocok dengan filter, terbaru lebih dulu
	// (created_at lalu id, menurun), beserta nama merchant. Tanpa lock dan tanpa payload.
	ListAdminWebhooks(ctx context.Context, filter AdminWebhookFilter) ([]AdminWebhook, error)
	// RetryFailedWebhook menjadwalkan ulang event failed untuk dikirim worker sekarang (status
	// retrying), tanpa mengubah AttemptCount. Error: ErrWebhookNotFound bila event tidak ada,
	// ErrWebhookNotRetryable bila statusnya bukan failed.
	RetryFailedWebhook(ctx context.Context, id uuid.UUID) (AdminWebhook, error)
}
