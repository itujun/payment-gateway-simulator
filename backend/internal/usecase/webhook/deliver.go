package webhook

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhookevent"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhooksig"
)

// saveTimeout membatasi penyimpanan hasil setelah ctx putaran dibatalkan (shutdown).
const saveTimeout = 5 * time.Second

// maxLastError membatasi panjang last_error (dalam karakter), karena pesan error bisa panjang.
const maxLastError = 500

// retryJitter menggeser jeda retry secara acak sampai ±20%, supaya event yang gagal bersamaan
// (mis. merchant down) tidak dicoba lagi bersamaan pula.
const retryJitter = 0.2

// DeliverDue menjalankan satu putaran: mengklaim paling banyak batchSize event yang jatuh tempo,
// mengirimnya dengan paling banyak concurrency pengiriman bersamaan, lalu menyimpan hasil
// masing-masing. Kembali setelah semua pengiriman selesai, dengan jumlah event yang diklaim.
//
// Merchant yang gagal dihubungi bukan error putaran: hasilnya dicatat di baris event. Error
// hanya untuk klaim atau penyimpanan yang gagal (database), digabung dengan errors.Join.
func (s *Service) DeliverDue(ctx context.Context, batchSize, concurrency int) (int, error) {
	if batchSize < 1 || concurrency < 1 {
		return 0, fmt.Errorf("webhook: deliver due: invalid batch size %d or concurrency %d", batchSize, concurrency)
	}
	now := s.now()
	claimed, err := s.webhooks.ClaimDueWebhooks(ctx, now, now.Add(s.cfg.Lease), batchSize)
	if err != nil {
		return 0, fmt.Errorf("webhook: deliver due: %w", err)
	}

	// slots adalah semaphore: setiap pengiriman memegang satu slot, jadi paling banyak
	// concurrency yang berjalan bersamaan.
	slots := make(chan struct{}, concurrency)
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, event := range claimed {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := s.deliver(ctx, event); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return len(claimed), errors.Join(errs...)
}

// deliver menjalankan satu percobaan untuk satu event yang sudah diklaim, lalu menyimpan hasilnya.
func (s *Service) deliver(ctx context.Context, event domain.ClaimedWebhook) error {
	result := s.attempt(ctx, event)

	// Hasil percobaan yang sudah terjadi tetap disimpan walau ctx dibatalkan (shutdown) di tengah
	// jalan. Bila tetap gagal, lease habis dan event dikirim ulang (at-least-once).
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()
	err := s.webhooks.SaveWebhookResult(saveCtx, result)
	if errors.Is(err, domain.ErrWebhookLeaseLost) {
		// Percobaan lain sudah memegang event ini; hasil percobaan itu yang berlaku.
		return nil
	}
	if err != nil {
		return fmt.Errorf("webhook %s: %w", event.ID, err)
	}
	return nil
}

// attempt menyusun, menandatangani, dan mengirim event, lalu mengubah jawabannya menjadi hasil.
// Body rusak dan secret yang tidak bisa dibuka gagal permanen tanpa mengirim apa pun: mengulang
// tidak akan memperbaikinya, dan webhook tanpa tanda tangan sah tidak boleh keluar.
func (s *Service) attempt(ctx context.Context, event domain.ClaimedWebhook) domain.WebhookAttemptResult {
	body, err := webhookevent.Envelope(event.ID, event.Type, event.CreatedAt, event.Data)
	if err != nil {
		return s.failed(event, nil, "invalid event data")
	}
	secret, err := s.secrets.DecryptWebhookSecret(event.WebhookSecretEncrypted)
	if err != nil {
		return s.failed(event, nil, "webhook secret cannot be decrypted")
	}

	header := http.Header{}
	header.Set(webhooksig.Header, webhooksig.Sign(secret, s.now(), body))
	header.Set(webhookevent.HeaderEventID, event.ID.String())
	header.Set(webhookevent.HeaderEventType, string(event.Type))

	status, err := s.sender.Send(ctx, event.TargetURL, header, body)
	var code *int
	if status != 0 {
		code = &status
	}
	switch {
	case err == nil && status >= 200 && status < 300:
		return domain.WebhookAttemptResult{
			ID:                 event.ID,
			AttemptCount:       event.AttemptCount,
			Status:             domain.WebhookDelivered,
			DeliveredAt:        new(s.now()),
			ResponseStatusCode: code,
		}
	case errors.Is(err, domain.ErrWebhookTargetInvalid):
		return s.failed(event, code, err.Error())
	case err != nil:
		return s.retryOrFail(event, code, err.Error())
	default:
		// 3xx juga gagal: redirect tidak diikuti, supaya webhook bertanda tangan tidak terkirim
		// ke host lain.
		return s.retryOrFail(event, code, fmt.Sprintf("merchant answered HTTP %d", status))
	}
}

// retryOrFail menjadwalkan percobaan berikutnya dengan backoff. Bila percobaan ini sudah yang
// ke-MaxAttempts, event menyerah menjadi failed dengan alasan kegagalan terakhir.
func (s *Service) retryOrFail(event domain.ClaimedWebhook, code *int, reason string) domain.WebhookAttemptResult {
	if event.AttemptCount >= s.cfg.MaxAttempts {
		return s.failed(event, code, reason)
	}
	return domain.WebhookAttemptResult{
		ID:                 event.ID,
		AttemptCount:       event.AttemptCount,
		Status:             domain.WebhookRetrying,
		NextRetryAt:        new(s.now().Add(s.retryDelay(event.AttemptCount))),
		ResponseStatusCode: code,
		LastError:          new(truncate(reason)),
	}
}

// retryDelay adalah jeda setelah percobaan ke-attempt gagal: RetryBase·2^(attempt-1), lalu
// dikali acak 0,8 sampai 1,2 (jitter). Dengan RetryBase 30 detik: sekitar 30 dtk, 1 mnt, 2 mnt, 4 mnt.
// attempt selalu ≥ 1 karena attempt_count naik saat klaim.
func (s *Service) retryDelay(attempt int) time.Duration {
	delay := s.cfg.RetryBase << (attempt - 1)  // geser kiri satu = kali dua
	spread := 1 + retryJitter*(2*s.random()-1) // random 0 → 0,8; 0,5 → 1; mendekati 1 → 1,2
	return time.Duration(float64(delay) * spread)
}

func (s *Service) failed(event domain.ClaimedWebhook, code *int, reason string) domain.WebhookAttemptResult {
	return domain.WebhookAttemptResult{
		ID:                 event.ID,
		AttemptCount:       event.AttemptCount,
		Status:             domain.WebhookFailed,
		ResponseStatusCode: code,
		LastError:          new(truncate(reason)),
	}
}

// truncate memotong pesan per karakter, bukan per byte, supaya huruf multi-byte tidak terbelah
// menjadi UTF-8 rusak yang ditolak kolom TEXT PostgreSQL.
func truncate(s string) string {
	runes := []rune(s)
	if len(runes) <= maxLastError {
		return s
	}
	return string(runes[:maxLastError])
}
