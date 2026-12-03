package admin

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

// ErrInvalidWebhookStatus berarti filter status daftar webhook bukan status yang dikenal. Handler
// memetakannya ke 400.
var ErrInvalidWebhookStatus = errors.New("admin: invalid webhook status filter")

// ListWebhooksInput adalah permintaan daftar webhook. Semua filter masih berupa teks dari query string;
// teks kosong berarti tidak dikirim client.
type ListWebhooksInput struct {
	// AdminUserID selalu dari access token.
	AdminUserID uuid.UUID
	// Status membatasi ke satu status pengiriman (pending, retrying, delivered, failed).
	Status string
	// MerchantID membatasi ke satu merchant tujuan (ID dari daftar akun).
	MerchantID string
	// Limit adalah jumlah event per halaman, 1 sampai keyset.MaxLimit; kosong = keyset.DefaultLimit.
	Limit string
	// Cursor adalah NextCursor dari halaman sebelumnya; kosong = halaman pertama.
	Cursor string
}

// WebhookPage adalah satu halaman daftar webhook, terbaru lebih dulu.
type WebhookPage struct {
	Webhooks []domain.AdminWebhook
	// NextCursor kosong berarti ini halaman terakhir.
	NextCursor string
}

// ListWebhooks mengambil satu halaman event webhook seluruh merchant, untuk memantau pengiriman dan
// menemukan event gagal. Merchant yang tidak dikenal menghasilkan halaman kosong, bukan error. Semua
// query diperiksa sebelum database disentuh. Hanya membaca, tanpa lock. Error:
//   - domain.ErrInvalidPageLimit, domain.ErrInvalidCursor, ErrInvalidWebhookStatus,
//     ErrInvalidOwnerID: query dari client tidak sah.
//   - domain.ErrUserNotFound, domain.ErrUserInactive: akun admin pemanggil hilang atau nonaktif.
func (s *Service) ListWebhooks(ctx context.Context, in ListWebhooksInput) (WebhookPage, error) {
	limit, err := keyset.ParseLimit(in.Limit)
	if err != nil {
		return WebhookPage{}, err
	}
	cursor, err := keyset.ParseCursor(in.Cursor)
	if err != nil {
		return WebhookPage{}, err
	}
	// Satu baris lebih supaya keyset.Page tahu masih ada halaman berikutnya.
	filter := domain.AdminWebhookFilter{Page: domain.PageFilter{Cursor: cursor, Limit: limit + 1}}
	if in.Status != "" {
		status := domain.WebhookStatus(in.Status)
		if !status.Valid() {
			return WebhookPage{}, ErrInvalidWebhookStatus
		}
		filter.Status = &status
	}
	if filter.MerchantID, err = parseOwnerID(in.MerchantID); err != nil {
		return WebhookPage{}, err
	}

	if err := s.requireActiveAdmin(ctx, in.AdminUserID); err != nil {
		return WebhookPage{}, err
	}

	rows, err := s.webhooks.ListAdminWebhooks(ctx, filter)
	if err != nil {
		return WebhookPage{}, err
	}
	rows, next := keyset.Page(rows, limit, func(w domain.AdminWebhook) domain.Cursor {
		return domain.Cursor{CreatedAt: w.CreatedAt, ID: w.ID}
	})
	return WebhookPage{Webhooks: rows, NextCursor: next}, nil
}

// RetryWebhookInput adalah permintaan mengirim ulang satu event webhook.
type RetryWebhookInput struct {
	// AdminUserID selalu dari access token.
	AdminUserID uuid.UUID
	// WebhookID adalah ID event dari daftar webhook, dari path.
	WebhookID uuid.UUID
}

// RetryWebhook menjadwalkan ulang event failed untuk dikirim sekarang, lalu membangunkan worker
// pengiriman. Pengiriman tetap dikerjakan worker (lease, tanda tangan, perlindungan SSRF), jadi admin
// mendapat jawaban sebelum merchant dihubungi: hasilnya terlihat di daftar webhook. Ini satu
// percobaan tambahan; bila gagal lagi, event langsung kembali failed. Error:
//   - domain.ErrUserNotFound / domain.ErrUserInactive: admin pemanggil hilang atau nonaktif,
//   - domain.ErrWebhookNotFound: event tidak ada,
//   - domain.ErrWebhookNotRetryable: status event bukan failed,
//   - error lain dari repository.
func (s *Service) RetryWebhook(ctx context.Context, in RetryWebhookInput) (domain.AdminWebhook, error) {
	if err := s.requireActiveAdmin(ctx, in.AdminUserID); err != nil {
		return domain.AdminWebhook{}, err
	}
	webhook, err := s.webhooks.RetryFailedWebhook(ctx, in.WebhookID)
	if err != nil {
		return domain.AdminWebhook{}, err
	}
	// Tanpa bel, event tetap terkirim di putaran worker berikutnya (paling lama WEBHOOK_POLL_INTERVAL).
	if s.retried != nil {
		s.retried.Notify()
	}
	return webhook, nil
}
