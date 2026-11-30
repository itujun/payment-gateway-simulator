package postgres

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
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
