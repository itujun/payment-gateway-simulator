package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
)

// SimulatedTopup menambah saldo satu wallet dalam satu transaction. Langkahnya sama dengan
// Transfer, hanya dengan satu wallet, jadi tidak ada urutan gembok yang perlu diatur:
//
//  1. Cari dan kunci wallet milik req.UserID sekaligus (LockWalletByUserID).
//  2. Cek ReferenceID di ledger (backstop idempotency bila catatan Redis hilang). Dicek setelah
//     lock, jadi request kembar dengan ReferenceID sama menunggu yang pertama selesai dulu.
//  3. Cek akun aktif, tambah saldo, lalu tulis satu baris ledger topup_simulated.
//
// Error apa pun sebelum COMMIT membatalkan semuanya: saldo dan ledger tidak berubah sedikit pun.
func (r *WalletRepository) SimulatedTopup(ctx context.Context, req domain.SimulatedTopupRequest) (domain.SimulatedTopup, error) {
	var result domain.SimulatedTopup
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		row, err := queries.LockWalletByUserID(ctx, req.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrWalletNotFound
		}
		if err != nil {
			return err
		}
		w, err := toDomainWallet(row.Wallet)
		if err != nil {
			return err
		}

		recorded, err := queries.ListTransactionsByReference(ctx, req.ReferenceID)
		if err != nil {
			return err
		}
		if len(recorded) > 0 {
			result, err = recordedSimulatedTopup(recorded, req, w.ID)
			return err
		}

		if !row.IsActive {
			return domain.ErrUserInactive
		}
		if err := w.Credit(req.Amount); err != nil {
			return err
		}
		err = queries.UpdateWalletBalance(ctx, sqlcgen.UpdateWalletBalanceParams{
			ID:      w.ID,
			Balance: numericFromMoney(w.Balance),
		})
		if err != nil {
			return err
		}
		entry, err := createLedgerEntry(ctx, queries, w, domain.TransactionTopupSimulated, req.Amount, req.ReferenceID)
		if err != nil {
			return err
		}

		result, err = toDomainSimulatedTopup(entry)
		return err
	})
	if err != nil {
		return domain.SimulatedTopup{}, fmt.Errorf("simulated topup: %w", err)
	}
	return result, nil
}

// recordedSimulatedTopup menyusun ulang top-up yang sudah tercatat dengan ReferenceID ini. Isinya
// wajib sama dengan req (wallet, nominal); selain itu ReferenceID dipakai untuk hal lain.
func recordedSimulatedTopup(rows []sqlcgen.Transaction, req domain.SimulatedTopupRequest, walletID uuid.UUID) (domain.SimulatedTopup, error) {
	if len(rows) != 1 || rows[0].Type != string(domain.TransactionTopupSimulated) || !ownedBy(rows[0], walletID) {
		return domain.SimulatedTopup{}, domain.ErrReferenceReused
	}
	topup, err := toDomainSimulatedTopup(rows[0])
	if err != nil {
		return domain.SimulatedTopup{}, err
	}
	if topup.Amount != req.Amount {
		return domain.SimulatedTopup{}, domain.ErrReferenceReused
	}
	return topup, nil
}

func toDomainSimulatedTopup(row sqlcgen.Transaction) (domain.SimulatedTopup, error) {
	entry, err := toWalletLedgerEntry(row)
	if err != nil {
		return domain.SimulatedTopup{}, err
	}
	return domain.SimulatedTopup{
		ReferenceID:  entry.ReferenceID,
		WalletID:     entry.WalletID,
		Amount:       entry.Amount,
		BalanceAfter: entry.BalanceAfter,
		CreatedAt:    entry.CreatedAt,
	}, nil
}
