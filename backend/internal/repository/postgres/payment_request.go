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

// PaymentRequestRepository menyimpan payment request (invoice) dengan query hasil sqlc.
type PaymentRequestRepository struct {
	pool *pgxpool.Pool
}

// NewPaymentRequestRepository membuat PaymentRequestRepository di atas pool yang sudah terhubung.
func NewPaymentRequestRepository(pool *pgxpool.Pool) *PaymentRequestRepository {
	return &PaymentRequestRepository{pool: pool}
}

// CreatePaymentRequest mencatat invoice pending baru. Cukup satu INSERT tanpa transaction dan
// tanpa lock: tidak ada saldo yang berubah, dan FK merchant_id sudah memastikan merchant-nya ada.
func (r *PaymentRequestRepository) CreatePaymentRequest(ctx context.Context, draft domain.PaymentRequestDraft) (domain.PaymentRequest, error) {
	row, err := sqlcgen.New(r.pool).CreatePaymentRequest(ctx, sqlcgen.CreatePaymentRequestParams{
		MerchantID:       draft.MerchantID,
		Amount:           numericFromMoney(draft.Amount),
		Description:      draft.Description,
		CallbackURL:      draft.CallbackURL,
		ExpiresInSeconds: int64(draft.TTL / time.Second),
	})
	if err != nil {
		return domain.PaymentRequest{}, fmt.Errorf("create payment request: %w", err)
	}
	return toDomainPaymentRequest(row)
}

// ExpireDuePaymentRequests menjalankan satu batch scanner auto-expire lewat satu UPDATE (lihat
// komentar query). Tanpa transaction tambahan: statement tunggal sudah atomik, dan lock baris
// dilepas begitu statement selesai.
func (r *PaymentRequestRepository) ExpireDuePaymentRequests(ctx context.Context, now time.Time, limit int) (int, error) {
	// Limit selalu dari usecase. Nol atau negatif adalah bug pemanggil, bukan "tanpa batas".
	if limit < 1 || limit > math.MaxInt32 {
		return 0, fmt.Errorf("expire due payment requests: invalid limit %d", limit)
	}
	n, err := sqlcgen.New(r.pool).ExpireDuePaymentRequests(ctx, sqlcgen.ExpireDuePaymentRequestsParams{
		Now:       now,
		BatchSize: int32(limit),
	})
	if err != nil {
		return 0, fmt.Errorf("expire due payment requests: %w", err)
	}
	// n paling banyak limit, yang sudah dicek muat di int32.
	return int(n), nil
}

// ListMerchantPaymentRequests membaca satu halaman invoice merchant beserta event webhook terbarunya
// lewat satu query (lihat komentar query), tanpa lock.
func (r *PaymentRequestRepository) ListMerchantPaymentRequests(
	ctx context.Context, merchantID uuid.UUID, page domain.PageFilter,
) ([]domain.MerchantPaymentRequest, error) {
	// Limit selalu dari usecase. Nol atau negatif adalah bug pemanggil, bukan "tanpa batas".
	if page.Limit < 1 || page.Limit > math.MaxInt32 {
		return nil, fmt.Errorf("list merchant payment requests: invalid limit %d", page.Limit)
	}
	params := sqlcgen.ListMerchantPaymentRequestsParams{MerchantID: merchantID, RowLimit: int32(page.Limit)}
	if page.Cursor != nil {
		params.BeforeCreatedAt = &page.Cursor.CreatedAt
		params.BeforeID = &page.Cursor.ID
	}

	rows, err := sqlcgen.New(r.pool).ListMerchantPaymentRequests(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list merchant payment requests: %w", err)
	}
	items := make([]domain.MerchantPaymentRequest, len(rows))
	for i, row := range rows {
		if items[i].Invoice, err = toDomainPaymentRequest(row.PaymentRequest); err != nil {
			return nil, err
		}
		if items[i].LatestWebhook, err = toWebhookSummary(row); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// toWebhookSummary menyalin kolom event dari LEFT JOIN. Ketiganya NULL bersama bila invoice belum
// punya event; kolom webhook_logs sendiri NOT NULL, jadi sebagian NULL berarti query-nya salah.
func toWebhookSummary(row sqlcgen.ListMerchantPaymentRequestsRow) (*domain.WebhookSummary, error) {
	switch {
	case row.WebhookEventType == nil && row.WebhookStatus == nil && row.WebhookAttemptCount == nil:
		return nil, nil
	case row.WebhookEventType == nil || row.WebhookStatus == nil || row.WebhookAttemptCount == nil:
		return nil, fmt.Errorf("payment request %s: incomplete webhook columns", row.PaymentRequest.ID)
	}
	return &domain.WebhookSummary{
		EventType:    domain.WebhookEventType(*row.WebhookEventType),
		Status:       domain.WebhookStatus(*row.WebhookStatus),
		AttemptCount: int(*row.WebhookAttemptCount),
	}, nil
}

// GetPaymentRequestForCheckout membaca invoice dan nama merchant-nya lewat satu JOIN, tanpa lock.
func (r *PaymentRequestRepository) GetPaymentRequestForCheckout(ctx context.Context, id uuid.UUID) (domain.CheckoutInvoice, error) {
	row, err := sqlcgen.New(r.pool).GetPaymentRequestForCheckout(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CheckoutInvoice{}, domain.ErrPaymentRequestNotFound
	}
	if err != nil {
		return domain.CheckoutInvoice{}, fmt.Errorf("get payment request for checkout: %w", err)
	}
	invoice, err := toDomainPaymentRequest(row.PaymentRequest)
	if err != nil {
		return domain.CheckoutInvoice{}, err
	}
	return domain.CheckoutInvoice{Invoice: invoice, MerchantName: row.BusinessName}, nil
}

func toDomainPaymentRequest(p sqlcgen.PaymentRequest) (domain.PaymentRequest, error) {
	amount, err := moneyFromNumeric(p.Amount)
	if err != nil {
		return domain.PaymentRequest{}, fmt.Errorf("payment request %s amount: %w", p.ID, err)
	}
	invoice := domain.PaymentRequest{
		ID:           p.ID,
		MerchantID:   p.MerchantID,
		Amount:       amount,
		Description:  p.Description,
		CallbackURL:  p.CallbackURL,
		Status:       domain.PaymentRequestStatus(p.Status),
		PaidByUserID: p.PaidByUserID,
		ExpiresAt:    p.ExpiresAt.UTC(),
		CreatedAt:    p.CreatedAt.UTC(),
		UpdatedAt:    p.UpdatedAt.UTC(),
	}
	if p.PaidAt != nil {
		invoice.PaidAt = new(p.PaidAt.UTC())
	}
	return invoice, nil
}
