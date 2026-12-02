package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhookevent"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RefundRepository menyimpan refund di PostgreSQL.
type RefundRepository struct {
	pool *pgxpool.Pool
}

// NewRefundRepository membuat RefundRepository di atas pool yang sudah terhubung.
func NewRefundRepository(pool *pgxpool.Pool) *RefundRepository {
	return &RefundRepository{pool: pool}
}

// RefundPayment me-refund penuh satu invoice dalam satu transaction. Urutan lock sama dengan
// Checkout (payment_requests → wallets → merchants), jadi refund dan checkout tidak bisa saling
// deadlock:
//
//  1. Kunci invoice. Refund lain untuk invoice yang sama menunggu di sini, lalu membaca hasil yang
//     sudah ditulis refund pertama. Invoice merchant lain dijawab seperti invoice yang tidak ada.
//  2. Refund dengan reference yang sama sudah tercatat (catatan Redis hilang): kembalikan apa
//     adanya, tanpa mencoba lagi. Dicek sebelum status, karena refund succeeded sudah membuat
//     invoice refunded.
//  3. Hanya invoice paid yang bisa di-refund.
//  4. Kunci wallet pembayar, lalu merchant. Merchant nonaktif ditolak; pembayar nonaktif tetap
//     menerima refund, karena uangnya memang milik pembayar.
//  5. Coba pindahkan uang: debit merchant, kredit wallet. Bila berhasil, simpan kedua saldo, dua
//     baris ledger, dan invoice menjadi refunded. Bila gagal, tidak ada yang disimpan selain
//     catatan kegagalannya.
//  6. Tulis baris refund dengan hasil akhirnya, lalu event refund.succeeded atau refund.failed ke
//     outbox.
//
// Error apa pun sebelum COMMIT membatalkan semuanya, termasuk baris refund dan event-nya.
func (r *RefundRepository) RefundPayment(ctx context.Context, req domain.RefundRequest) (domain.Refund, error) {
	var result domain.Refund
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		row, err := queries.LockPaymentRequestByID(ctx, req.PaymentRequestID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrPaymentRequestNotFound
		}
		if err != nil {
			return err
		}
		invoice, err := toDomainPaymentRequest(row)
		if err != nil {
			return err
		}
		if invoice.MerchantID != req.MerchantID {
			return domain.ErrPaymentRequestNotFound
		}

		prior, err := queries.GetRefundByReferenceID(ctx, req.ReferenceID)
		switch {
		case err == nil:
			if prior.PaymentRequestID != invoice.ID {
				return domain.ErrReferenceReused
			}
			result, err = toDomainRefund(prior)
			return err
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}

		switch invoice.Status {
		case domain.PaymentRequestPaid:
		case domain.PaymentRequestRefunded:
			return domain.ErrPaymentRequestAlreadyRefunded
		case domain.PaymentRequestPending, domain.PaymentRequestExpired:
			return domain.ErrPaymentRequestNotRefundable
		default:
			return fmt.Errorf("payment request %s has unknown status %q", invoice.ID, invoice.Status)
		}
		// Invoice paid selalu punya pembayar (chk_payment_requests_paid), dan setiap user punya
		// wallet, jadi kegagalan di sini berarti data tidak konsisten.
		if invoice.PaidByUserID == nil {
			return fmt.Errorf("paid payment request %s has no payer", invoice.ID)
		}
		walletRow, err := queries.LockWalletByUserID(ctx, *invoice.PaidByUserID)
		if err != nil {
			return fmt.Errorf("wallet of payer %s: %w", *invoice.PaidByUserID, err)
		}
		w, err := toDomainWallet(walletRow.Wallet)
		if err != nil {
			return err
		}
		merchantRow, err := queries.LockMerchantByID(ctx, invoice.MerchantID)
		if err != nil {
			return err
		}
		if !merchantRow.IsActive {
			return domain.ErrMerchantInactive
		}
		m, err := toDomainMerchant(merchantRow.Merchant)
		if err != nil {
			return err
		}

		failure, err := moveRefund(&m, &w, invoice.Amount)
		if err != nil {
			return err
		}
		if failure == nil {
			if err := applyRefund(ctx, queries, invoice, m, w, req); err != nil {
				return err
			}
		}

		refundRow, err := queries.CreateRefund(ctx, sqlcgen.CreateRefundParams{
			PaymentRequestID: invoice.ID,
			MerchantID:       invoice.MerchantID,
			Amount:           numericFromMoney(invoice.Amount),
			Status:           string(refundStatus(failure)),
			Reason:           req.Reason,
			FailureCode:      (*string)(failure),
			ReferenceID:      req.ReferenceID,
		})
		// Dua refund serentak untuk invoice berbeda dengan reference yang sama: keduanya lolos
		// langkah 2 karena mengunci invoice berbeda, dan yang kedua ditolak di sini.
		if isUniqueViolation(err, "refunds_reference_id_key") {
			return domain.ErrReferenceReused
		}
		if err != nil {
			return err
		}
		result, err = toDomainRefund(refundRow)
		if err != nil {
			return err
		}
		typ, payload, err := webhookevent.Refund(result)
		if err != nil {
			return err
		}
		return enqueueInvoiceEvent(ctx, queries, invoice, typ, payload)
	})
	if err != nil {
		return domain.Refund{}, fmt.Errorf("refund payment: %w", err)
	}
	return result, nil
}

// ListMerchantRefunds membaca satu halaman riwayat refund merchant lewat satu JOIN ke invoice, tanpa lock.
func (r *RefundRepository) ListMerchantRefunds(
	ctx context.Context, merchantID uuid.UUID, page domain.PageFilter,
) ([]domain.MerchantRefund, error) {
	// Limit selalu dari usecase. Nol atau negatif adalah bug pemanggil, bukan "tanpa batas".
	if page.Limit < 1 || page.Limit > math.MaxInt32 {
		return nil, fmt.Errorf("list merchant refunds: invalid limit %d", page.Limit)
	}
	params := sqlcgen.ListMerchantRefundsParams{MerchantID: merchantID, RowLimit: int32(page.Limit)}
	if page.Cursor != nil {
		params.BeforeCreatedAt = &page.Cursor.CreatedAt
		params.BeforeID = &page.Cursor.ID
	}

	rows, err := sqlcgen.New(r.pool).ListMerchantRefunds(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list merchant refunds: %w", err)
	}
	items := make([]domain.MerchantRefund, len(rows))
	for i, row := range rows {
		if items[i].Refund, err = toDomainRefund(row.Refund); err != nil {
			return nil, err
		}
		items[i].PaymentDescription = row.PaymentDescription
	}
	return items, nil
}

// moveRefund memindahkan amount dari merchant ke wallet pada salinan yang sudah dikunci. Saldo yang
// tidak cukup atau melewati batas bukan error, melainkan kode kegagalan refund; saldo yang sudah
// berubah di salinan itu tidak pernah disimpan. Hasil nil berarti kedua saldo sudah berubah.
func moveRefund(m *domain.Merchant, w *domain.Wallet, amount domain.Money) (*domain.RefundFailureCode, error) {
	err := m.Debit(amount)
	if errors.Is(err, domain.ErrInsufficientBalance) {
		return new(domain.RefundInsufficientMerchantBalance), nil
	}
	if err != nil {
		return nil, err
	}
	err = w.Credit(amount)
	if errors.Is(err, domain.ErrBalanceLimitExceeded) {
		return new(domain.RefundWalletBalanceLimit), nil
	}
	return nil, err
}

// applyRefund menyimpan refund yang berhasil: kedua saldo, baris ledger refund_out (merchant) dan
// refund_in (wallet) dengan reference refund, lalu invoice menjadi refunded.
func applyRefund(ctx context.Context, queries *sqlcgen.Queries, invoice domain.PaymentRequest, m domain.Merchant, w domain.Wallet, req domain.RefundRequest) error {
	err := queries.UpdateMerchantBalance(ctx, sqlcgen.UpdateMerchantBalanceParams{
		ID:      m.ID,
		Balance: numericFromMoney(m.Balance),
	})
	if err != nil {
		return err
	}
	err = queries.UpdateWalletBalance(ctx, sqlcgen.UpdateWalletBalanceParams{
		ID:      w.ID,
		Balance: numericFromMoney(w.Balance),
	})
	if err != nil {
		return err
	}
	_, err = createInvoiceLedgerEntry(ctx, queries, invoiceEntry{
		merchantID: &m.ID, typ: domain.TransactionRefundOut, balanceAfter: m.Balance,
	}, invoice, req.ReferenceID)
	if err != nil {
		return err
	}
	_, err = createInvoiceLedgerEntry(ctx, queries, invoiceEntry{
		walletID: &w.ID, typ: domain.TransactionRefundIn, balanceAfter: w.Balance,
	}, invoice, req.ReferenceID)
	if err != nil {
		return err
	}
	_, err = queries.MarkPaymentRequestRefunded(ctx, invoice.ID)
	return err
}

// refundStatus adalah status refund dengan kode kegagalan failure (nil berarti berhasil).
func refundStatus(failure *domain.RefundFailureCode) domain.RefundStatus {
	if failure == nil {
		return domain.RefundSucceeded
	}
	return domain.RefundFailed
}

func toDomainRefund(r sqlcgen.Refund) (domain.Refund, error) {
	amount, err := moneyFromNumeric(r.Amount)
	if err != nil {
		return domain.Refund{}, err
	}
	return domain.Refund{
		ID:               r.ID,
		PaymentRequestID: r.PaymentRequestID,
		MerchantID:       r.MerchantID,
		Amount:           amount,
		Status:           domain.RefundStatus(r.Status),
		Reason:           r.Reason,
		FailureCode:      (*domain.RefundFailureCode)(r.FailureCode),
		ReferenceID:      r.ReferenceID,
		CreatedAt:        r.CreatedAt.UTC(),
	}, nil
}
