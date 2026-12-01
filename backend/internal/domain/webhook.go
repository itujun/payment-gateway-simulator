package domain

import "errors"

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

// ErrWebhookTargetInvalid berarti tujuan webhook tidak akan pernah bisa dikirimi: URL rusak, skema
// bukan http/https, atau alamatnya diblokir perlindungan SSRF (localhost, IP privat, metadata
// cloud). Mengulang tidak menolong, jadi pengiriman dianggap gagal permanen tanpa retry (T2.7).
var ErrWebhookTargetInvalid = errors.New("webhook target invalid")
