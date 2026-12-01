package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhookevent"
	"github.com/jackc/pgx/v5"
)

// Checkout membayar invoice dengan saldo wallet dalam satu transaction. Urutan lock mengikuti jalur
// invoice (payment_requests → wallets → merchants), sama dengan RefundPayment, jadi keduanya tidak
// bisa saling deadlock:
//
//  1. Kunci invoice. Checkout lain untuk invoice yang sama menunggu di sini, lalu membaca status
//     yang sudah ditulis checkout pertama.
//  2. Invoice yang sudah paid oleh user yang sama disusun ulang dari baris payment_out-nya (retry
//     dari tab lain atau dengan Idempotency-Key baru). Dicek sebelum aturan lain, supaya retry
//     pembayaran yang sudah terjadi tetap sukses walau saldo atau status akun berubah sesudahnya.
//  3. Status dan batas bayar (IsExpired pada req.Now, karena scanner bisa terlambat).
//  4. Kunci wallet pembayar, lalu merchant; tolak akun nonaktif di kedua sisi.
//  5. Debit wallet, credit merchant, dua baris ledger, lalu invoice menjadi paid.
//  6. Tulis event payment.succeeded ke outbox webhook_logs. Worker mengirimnya setelah COMMIT.
//
// Error apa pun sebelum COMMIT membatalkan semuanya: saldo, ledger, status invoice, dan event
// webhook tidak berubah. Retry (langkah 2) tidak menulis event baru.
func (r *PaymentRequestRepository) Checkout(ctx context.Context, req domain.CheckoutRequest) (domain.Checkout, error) {
	var result domain.Checkout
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

		if invoice.Status == domain.PaymentRequestPaid && invoice.PaidBy(req.UserID) {
			result, err = recordedCheckout(ctx, queries, invoice)
			return err
		}
		switch {
		case invoice.Status == domain.PaymentRequestPaid || invoice.Status == domain.PaymentRequestRefunded:
			return domain.ErrPaymentRequestAlreadyPaid
		case invoice.IsExpired(req.Now):
			return domain.ErrPaymentRequestExpired
		case invoice.Status != domain.PaymentRequestPending:
			return fmt.Errorf("payment request %s has unknown status %q", invoice.ID, invoice.Status)
		}

		walletRow, err := queries.LockWalletByUserID(ctx, req.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrWalletNotFound
		}
		if err != nil {
			return err
		}
		if !walletRow.IsActive {
			return domain.ErrUserInactive
		}
		w, err := toDomainWallet(walletRow.Wallet)
		if err != nil {
			return err
		}

		// FK merchant_id menjamin barisnya ada, jadi ErrNoRows di sini bukan kasus bisnis.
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

		if err := w.Debit(invoice.Amount); err != nil {
			return err
		}
		if err := m.Credit(invoice.Amount); err != nil {
			return err
		}
		err = queries.UpdateWalletBalance(ctx, sqlcgen.UpdateWalletBalanceParams{
			ID:      w.ID,
			Balance: numericFromMoney(w.Balance),
		})
		if err != nil {
			return err
		}
		err = queries.UpdateMerchantBalance(ctx, sqlcgen.UpdateMerchantBalanceParams{
			ID:      m.ID,
			Balance: numericFromMoney(m.Balance),
		})
		if err != nil {
			return err
		}

		out, err := createInvoiceLedgerEntry(ctx, queries, invoiceEntry{
			walletID: &w.ID, typ: domain.TransactionPaymentOut, balanceAfter: w.Balance,
		}, invoice, req.ReferenceID)
		if err != nil {
			return err
		}
		_, err = createInvoiceLedgerEntry(ctx, queries, invoiceEntry{
			merchantID: &m.ID, typ: domain.TransactionPaymentIn, balanceAfter: m.Balance,
		}, invoice, req.ReferenceID)
		if err != nil {
			return err
		}

		paidRow, err := queries.MarkPaymentRequestPaid(ctx, sqlcgen.MarkPaymentRequestPaidParams{
			ID:           invoice.ID,
			PaidByUserID: req.UserID,
		})
		if err != nil {
			return err
		}
		paid, err := toDomainPaymentRequest(paidRow)
		if err != nil {
			return err
		}
		if err := enqueuePaymentSucceeded(ctx, queries, paid); err != nil {
			return err
		}

		result, err = toDomainCheckout(paid, out)
		return err
	})
	if err != nil {
		return domain.Checkout{}, fmt.Errorf("checkout: %w", err)
	}
	return result, nil
}

// recordedCheckout menyusun ulang pembayaran invoice yang sudah paid dari baris payment_out-nya,
// sumber yang sama dengan pembayaran baru, jadi hasil keduanya identik.
func recordedCheckout(ctx context.Context, queries *sqlcgen.Queries, invoice domain.PaymentRequest) (domain.Checkout, error) {
	out, err := queries.GetPaymentRequestTransaction(ctx, sqlcgen.GetPaymentRequestTransactionParams{
		PaymentRequestID: invoice.ID,
		Type:             string(domain.TransactionPaymentOut),
	})
	if err != nil {
		// Invoice paid tanpa baris payment_out berarti data tidak konsisten, bukan "belum dibayar".
		return domain.Checkout{}, fmt.Errorf("payment_out of paid payment request %s: %w", invoice.ID, err)
	}
	return toDomainCheckout(invoice, out)
}

// enqueuePaymentSucceeded menulis event payment.succeeded untuk invoice yang baru dibayar ke
// outbox, di transaction checkout yang sama.
func enqueuePaymentSucceeded(ctx context.Context, queries *sqlcgen.Queries, paid domain.PaymentRequest) error {
	payload, err := webhookevent.PaymentSucceeded(paid)
	if err != nil {
		return err
	}
	return enqueueInvoiceEvent(ctx, queries, paid, domain.WebhookPaymentSucceeded, payload)
}

// enqueueInvoiceEvent menulis satu event tentang invoice ke outbox, di transaction pemicunya.
// Event milik merchant invoice, dan tujuannya callback_url invoice.
func enqueueInvoiceEvent(ctx context.Context, queries *sqlcgen.Queries, invoice domain.PaymentRequest, typ domain.WebhookEventType, payload []byte) error {
	return queries.CreateWebhookLog(ctx, sqlcgen.CreateWebhookLogParams{
		MerchantID:       invoice.MerchantID,
		PaymentRequestID: invoice.ID,
		EventType:        string(typ),
		Payload:          payload,
		TargetURL:        invoice.CallbackURL,
	})
}

// invoiceEntry adalah sisi baris ledger invoice: pemiliknya (wallet atau merchant, tepat satu),
// jenisnya, dan saldo pemilik itu setelah berubah.
type invoiceEntry struct {
	walletID     *uuid.UUID
	merchantID   *uuid.UUID
	typ          domain.TransactionType
	balanceAfter domain.Money
}

// createInvoiceLedgerEntry menulis satu baris ledger yang terkait invoice sebesar nominal invoice.
func createInvoiceLedgerEntry(ctx context.Context, queries *sqlcgen.Queries, e invoiceEntry, invoice domain.PaymentRequest, referenceID uuid.UUID) (sqlcgen.Transaction, error) {
	row, err := queries.CreatePaymentRequestTransaction(ctx, sqlcgen.CreatePaymentRequestTransactionParams{
		WalletID:         e.walletID,
		MerchantID:       e.merchantID,
		Type:             string(e.typ),
		Amount:           numericFromMoney(invoice.Amount),
		BalanceAfter:     numericFromMoney(e.balanceAfter),
		ReferenceID:      referenceID,
		PaymentRequestID: &invoice.ID,
	})
	// Reference yang sudah dipakai event lain (mis. Idempotency-Key yang sama untuk invoice lain
	// setelah catatan Redis hilang) ditolak UNIQUE (reference_id, type).
	if isUniqueViolation(err, "uq_transactions_reference_type") {
		return sqlcgen.Transaction{}, domain.ErrReferenceReused
	}
	return row, err
}

func toDomainCheckout(invoice domain.PaymentRequest, out sqlcgen.Transaction) (domain.Checkout, error) {
	entry, err := toWalletLedgerEntry(out)
	if err != nil {
		return domain.Checkout{}, err
	}
	return domain.Checkout{
		Invoice:      invoice,
		ReferenceID:  entry.ReferenceID,
		WalletID:     entry.WalletID,
		BalanceAfter: entry.BalanceAfter,
	}, nil
}
