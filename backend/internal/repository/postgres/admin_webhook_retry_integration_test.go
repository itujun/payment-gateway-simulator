//go:build integration

package postgres_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// markFailed mengubah event menjadi failed setelah attempts percobaan, seperti hasil worker setelah
// percobaan terakhir gagal.
func (f webhookFixture) markFailed(t *testing.T, id uuid.UUID, attempts int) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), `
		UPDATE webhook_logs SET status = 'failed', next_retry_at = NULL, attempt_count = $2,
			last_attempted_at = $3, response_status_code = 500, last_error = 'merchant answered HTTP 500'
		WHERE id = $1`, id, attempts, f.now); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
}

func TestRetryFailedWebhook(t *testing.T) {
	f := newWebhookFixture(t)
	id := f.event(t, "pending", new(f.now))
	f.markFailed(t, id, 5)
	before := time.Now()

	got, err := f.repo.RetryFailedWebhook(t.Context(), id)
	if err != nil {
		t.Fatalf("RetryFailedWebhook: %v", err)
	}
	// Status retrying dengan jadwal sekarang; percobaan dan hasil terakhir tetap, untuk dibaca admin.
	if got.ID != id || got.MerchantID != f.merchantID || got.MerchantName != "TokoKopi" ||
		got.Status != domain.WebhookRetrying || got.AttemptCount != 5 ||
		got.ResponseStatusCode == nil || *got.ResponseStatusCode != 500 ||
		got.LastError == nil || *got.LastError != "merchant answered HTTP 500" || got.DeliveredAt != nil {
		t.Errorf("retried webhook = %+v", got)
	}
	// Jadwal dari now() database: tidak jauh dari jam test.
	if got.NextRetryAt == nil || got.NextRetryAt.Before(before.Add(-time.Minute)) || got.NextRetryAt.After(time.Now().Add(time.Minute)) {
		t.Errorf("next retry = %v, want about now", got.NextRetryAt)
	} else {
		assertUTC(t, *got.NextRetryAt)
	}

	// Worker langsung bisa mengklaimnya sebagai percobaan ke-6 (attempt_count tidak di-reset), dan
	// hasilnya tersimpan dengan token itu.
	claimed := f.claim(t, time.Now().UTC().Add(time.Minute), 10)
	if len(claimed) != 1 || claimed[0].ID != id || claimed[0].AttemptCount != 6 {
		t.Fatalf("claimed %+v, want event %s as attempt 6", claimed, id)
	}
	err = f.repo.SaveWebhookResult(t.Context(), domain.WebhookAttemptResult{
		ID: id, AttemptCount: 6, Status: domain.WebhookDelivered, DeliveredAt: new(f.now), ResponseStatusCode: new(200),
	})
	if err != nil {
		t.Fatalf("SaveWebhookResult: %v", err)
	}
	if res := f.result(t, id); res != "delivered 6 - set 200 -" {
		t.Errorf("after the extra attempt = %q, want %q", res, "delivered 6 - set 200 -")
	}
}

// Hanya event failed yang bisa dikirim ulang; yang lain tidak berubah sama sekali.
func TestRetryFailedWebhook_NotRetryable(t *testing.T) {
	f := newWebhookFixture(t)
	for _, status := range []string{"pending", "retrying", "delivered"} {
		t.Run(status, func(t *testing.T) {
			var next *time.Time
			if status != "delivered" {
				next = new(f.now)
			}
			id := f.event(t, status, next)
			before := f.result(t, id)

			_, err := f.repo.RetryFailedWebhook(t.Context(), id)
			if !errors.Is(err, domain.ErrWebhookNotRetryable) {
				t.Errorf("err = %v, want ErrWebhookNotRetryable", err)
			}
			if after := f.result(t, id); after != before {
				t.Errorf("row changed from %q to %q", before, after)
			}
		})
	}
}

func TestRetryFailedWebhook_NotFound(t *testing.T) {
	f := newWebhookFixture(t)

	if _, err := f.repo.RetryFailedWebhook(t.Context(), uuid.New()); !errors.Is(err, domain.ErrWebhookNotFound) {
		t.Errorf("err = %v, want ErrWebhookNotFound", err)
	}
}

// Sepuluh kirim ulang bersamaan untuk satu event: tepat satu yang menjadwalkan, sisanya membaca status
// retrying setelah menunggu lock baris dan mendapat ErrWebhookNotRetryable.
func TestRetryFailedWebhook_Concurrent(t *testing.T) {
	f := newWebhookFixture(t)
	id := f.event(t, "pending", new(f.now))
	f.markFailed(t, id, 5)

	errs := concurrently(t, f.pool, 10, func(int) error {
		_, err := f.repo.RetryFailedWebhook(t.Context(), id)
		return err
	})
	var ok, notRetryable int
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, domain.ErrWebhookNotRetryable):
			notRetryable++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 || notRetryable != 9 {
		t.Errorf("scheduled %d, rejected %d; want 1 and 9", ok, notRetryable)
	}
	if res := f.result(t, id); res != "retrying 5 set - 500 merchant answered HTTP 500" {
		t.Errorf("row = %q, want retrying with attempt_count still 5", res)
	}
}

func TestRetryFailedWebhook_DatabaseDown(t *testing.T) {
	f := newWebhookFixture(t)
	f.pool.Close()

	_, err := f.repo.RetryFailedWebhook(t.Context(), uuid.New())
	if err == nil || errors.Is(err, domain.ErrWebhookNotFound) || errors.Is(err, domain.ErrWebhookNotRetryable) {
		t.Errorf("err = %v, want a database error, not a 404/409 error", err)
	}
}
