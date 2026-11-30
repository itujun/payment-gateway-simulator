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
