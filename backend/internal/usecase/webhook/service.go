// Package webhook berisi pengiriman webhook PayWaySim ke merchant (T2.7): mengklaim event outbox,
// menyusun dan menandatangani body, mengirimnya, lalu memutuskan dan menyimpan hasilnya.
package webhook

import (
	"context"
	"net/http"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Sender mengirim satu webhook dan mengembalikan status HTTP dari merchant. Di production diisi
// *webhookhttp.Sender, yang menolak alamat privat saat dial dan membatasi waktu per percobaan.
// Error yang membungkus domain.ErrWebhookTargetInvalid berarti tujuan tidak akan pernah bisa
// dikirimi. net/http dipakai hanya untuk tipe http.Header.
type Sender interface {
	Send(ctx context.Context, rawURL string, header http.Header, body []byte) (int, error)
}

// SecretOpener membuka webhook secret merchant yang tersimpan terenkripsi. Di production diisi
// *credential.Issuer.
type SecretOpener interface {
	DecryptWebhookSecret(encrypted string) (string, error)
}

// Config adalah pengaturan pengiriman.
type Config struct {
	// Lease adalah lama event yang diklaim tidak jatuh tempo lagi. Wajib lebih panjang dari batas
	// waktu Sender (dicek config, T2.7d), supaya event hanya diklaim ulang bila worker mati.
	Lease time.Duration
	// RetryDelay adalah jeda sebelum percobaan berikutnya setelah gagal. Tetap sampai backoff T2.8.
	RetryDelay time.Duration
}

// Service mengirim webhook dari outbox.
type Service struct {
	webhooks domain.WebhookRepository
	sender   Sender
	secrets  SecretOpener
	cfg      Config
	// now adalah jam Service; test menggantinya supaya waktu bisa ditentukan.
	now func() time.Time
}

// NewService membuat Service. Di production, webhooks diisi *postgres.WebhookRepository. Lease
// atau RetryDelay yang tidak positif berarti salah rakit, jadi panic saat server dirakit.
func NewService(webhooks domain.WebhookRepository, sender Sender, secrets SecretOpener, cfg Config) *Service {
	if cfg.Lease <= 0 || cfg.RetryDelay <= 0 {
		panic("webhook: Lease and RetryDelay must be positive")
	}
	return &Service{webhooks: webhooks, sender: sender, secrets: secrets, cfg: cfg, now: time.Now}
}
