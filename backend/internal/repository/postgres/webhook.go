package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WebhookRepository mengimplementasikan domain.WebhookRepository dengan PostgreSQL.
type WebhookRepository struct {
	pool *pgxpool.Pool
}

// NewWebhookRepository membuat WebhookRepository di atas pool koneksi yang sudah ada.
func NewWebhookRepository(pool *pgxpool.Pool) *WebhookRepository {
	return &WebhookRepository{pool: pool}
}

// ClaimDueWebhooks mengklaim satu batch event lewat satu statement (lihat komentar query). Tanpa
// transaction tambahan: lock baris dilepas begitu statement selesai, dan lease yang menjaga event
// selama dikirim.
func (r *WebhookRepository) ClaimDueWebhooks(ctx context.Context, now, leaseUntil time.Time, limit int) ([]domain.ClaimedWebhook, error) {
	// Limit selalu dari usecase. Nol atau negatif adalah bug pemanggil, bukan "tanpa batas".
	if limit < 1 || limit > math.MaxInt32 {
		return nil, fmt.Errorf("claim due webhooks: invalid limit %d", limit)
	}
	// Lease yang tidak di depan now membuat event langsung jatuh tempo lagi dan dikirim dua kali.
	if !leaseUntil.After(now) {
		return nil, fmt.Errorf("claim due webhooks: lease %s not after %s", leaseUntil, now)
	}
	rows, err := sqlcgen.New(r.pool).ClaimDueWebhooks(ctx, sqlcgen.ClaimDueWebhooksParams{
		Now:        now,
		LeaseUntil: leaseUntil,
		BatchSize:  int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("claim due webhooks: %w", err)
	}
	claimed := make([]domain.ClaimedWebhook, len(rows))
	for i, row := range rows {
		claimed[i] = domain.ClaimedWebhook{
			ID:                     row.ID,
			MerchantID:             row.MerchantID,
			PaymentRequestID:       row.PaymentRequestID,
			Type:                   domain.WebhookEventType(row.EventType),
			Data:                   row.Payload,
			TargetURL:              row.TargetURL,
			AttemptCount:           int(row.AttemptCount),
			CreatedAt:              row.CreatedAt.UTC(),
			WebhookSecretEncrypted: row.WebhookSecretEncrypted,
		}
	}
	return claimed, nil
}

// SaveWebhookResult menyimpan hasil percobaan. Kombinasi status dan kolom yang tidak cocok
// (mis. delivered tanpa DeliveredAt) ditolak CHECK tabel dan dikembalikan sebagai error biasa.
func (r *WebhookRepository) SaveWebhookResult(ctx context.Context, res domain.WebhookAttemptResult) error {
	if res.AttemptCount < 1 || res.AttemptCount > math.MaxInt32 {
		return fmt.Errorf("save webhook result: invalid attempt %d", res.AttemptCount)
	}
	var statusCode *int32
	if res.ResponseStatusCode != nil {
		code := *res.ResponseStatusCode
		// Status HTTP selalu tiga digit; selain itu bug pemanggil.
		if code < 100 || code > 999 {
			return fmt.Errorf("save webhook result: invalid status code %d", code)
		}
		statusCode = new(int32(code))
	}
	n, err := sqlcgen.New(r.pool).SaveWebhookResult(ctx, sqlcgen.SaveWebhookResultParams{
		Status:             string(res.Status),
		NextRetryAt:        res.NextRetryAt,
		DeliveredAt:        res.DeliveredAt,
		ResponseStatusCode: statusCode,
		LastError:          res.LastError,
		ID:                 res.ID,
		AttemptCount:       int32(res.AttemptCount),
	})
	if err != nil {
		return fmt.Errorf("save webhook result %s: %w", res.ID, err)
	}
	if n == 0 {
		return domain.ErrWebhookLeaseLost
	}
	return nil
}

// ListAdminWebhooks membaca satu halaman daftar webhook admin. Tanpa transaction dan lock: daftar ini
// hanya foto, dan status yang sedang diubah worker cukup terlihat di muat ulang berikutnya.
func (r *WebhookRepository) ListAdminWebhooks(ctx context.Context, filter domain.AdminWebhookFilter) ([]domain.AdminWebhook, error) {
	page := filter.Page
	// Limit selalu dari usecase. Nol atau negatif adalah bug pemanggil, bukan "tanpa batas".
	if page.Limit < 1 || page.Limit > math.MaxInt32 {
		return nil, fmt.Errorf("list admin webhooks: invalid limit %d", page.Limit)
	}
	params := sqlcgen.ListAdminWebhooksParams{MerchantID: filter.MerchantID, RowLimit: int32(page.Limit)}
	if filter.Status != nil {
		status := string(*filter.Status)
		params.Status = &status
	}
	if page.Cursor != nil {
		params.BeforeCreatedAt = &page.Cursor.CreatedAt
		params.BeforeID = &page.Cursor.ID
	}

	rows, err := sqlcgen.New(r.pool).ListAdminWebhooks(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list admin webhooks: %w", err)
	}
	webhooks := make([]domain.AdminWebhook, len(rows))
	for i, row := range rows {
		webhooks[i] = toDomainAdminWebhook(row)
	}
	return webhooks, nil
}

// RetryFailedWebhook menjadwalkan ulang satu event failed lewat satu UPDATE bersyarat (lihat komentar
// query). Bila tidak ada baris yang berubah, status event dibaca untuk memilih error yang tepat.
func (r *WebhookRepository) RetryFailedWebhook(ctx context.Context, id uuid.UUID) (domain.AdminWebhook, error) {
	queries := sqlcgen.New(r.pool)
	row, err := queries.RetryFailedWebhook(ctx, id)
	if err == nil {
		// Kolom hasil query sama dengan ListAdminWebhooks, jadi tipe barisnya bisa dikonversi langsung.
		return toDomainAdminWebhook(sqlcgen.ListAdminWebhooksRow(row)), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.AdminWebhook{}, fmt.Errorf("retry webhook %s: %w", id, err)
	}
	// Status dibaca terpisah, jadi bisa saja sudah berubah lagi; cukup untuk memilih 404 atau 409.
	if _, err := queries.GetWebhookStatus(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return domain.AdminWebhook{}, domain.ErrWebhookNotFound
	} else if err != nil {
		return domain.AdminWebhook{}, fmt.Errorf("webhook %s status: %w", id, err)
	}
	return domain.AdminWebhook{}, domain.ErrWebhookNotRetryable
}

// toDomainAdminWebhook menyalin satu baris daftar webhook admin; waktu dalam UTC.
func toDomainAdminWebhook(row sqlcgen.ListAdminWebhooksRow) domain.AdminWebhook {
	return domain.AdminWebhook{
		ID:                 row.ID,
		MerchantID:         row.MerchantID,
		MerchantName:       row.MerchantName,
		PaymentRequestID:   row.PaymentRequestID,
		Type:               domain.WebhookEventType(row.EventType),
		TargetURL:          row.TargetURL,
		Status:             domain.WebhookStatus(row.Status),
		AttemptCount:       int(row.AttemptCount),
		NextRetryAt:        utcPtr(row.NextRetryAt),
		LastAttemptedAt:    utcPtr(row.LastAttemptedAt),
		ResponseStatusCode: intPtr(row.ResponseStatusCode),
		LastError:          row.LastError,
		DeliveredAt:        utcPtr(row.DeliveredAt),
		CreatedAt:          row.CreatedAt.UTC(),
	}
}

// utcPtr menyalin waktu kolom nullable ke UTC, seperti kolom waktu lain yang dibaca repository.
func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	return new(t.UTC())
}

// intPtr menyalin kolom INT nullable ke int.
func intPtr(n *int32) *int {
	if n == nil {
		return nil
	}
	return new(int(*n))
}
