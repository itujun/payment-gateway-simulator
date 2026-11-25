package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
)

// Transfer memindahkan saldo antar dua wallet user dalam satu transaction. Langkahnya:
//
//  1. Cari ID wallet pengirim. Tanpa lock, karena ID wallet tidak pernah berubah.
//  2. Kunci kedua wallet, UUID terkecil lebih dulu apa pun arah transfernya. Dua transfer
//     berlawanan arah (A→B dan B→A) jadi mengantre di gembok yang sama, bukan saling menunggu
//     selamanya (deadlock).
//  3. Cek ReferenceID di ledger (backstop idempotency bila catatan Redis hilang). Dicek setelah
//     lock, jadi request kembar dengan ReferenceID sama menunggu yang pertama selesai dulu.
//  4. Cek aturan, ubah kedua saldo, lalu tulis dua baris ledger.
//
// Error apa pun sebelum COMMIT membatalkan semuanya: saldo dan ledger tidak berubah sedikit pun.
func (r *WalletRepository) Transfer(ctx context.Context, req domain.TransferRequest) (domain.Transfer, error) {
	var result domain.Transfer
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		senderID, err := queries.GetWalletIDByUserID(ctx, req.SenderUserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrWalletNotFound
		}
		if err != nil {
			return err
		}
		if senderID == req.RecipientWalletID {
			// Satu baris yang dikurangi lalu ditambah akan menimpa hasil pengurangannya.
			return domain.ErrSelfTransfer
		}

		sender, recipient, err := lockTransferWallets(ctx, queries, senderID, req.RecipientWalletID)
		if err != nil {
			return err
		}

		recorded, err := queries.ListTransactionsByReference(ctx, req.ReferenceID)
		if err != nil {
			return err
		}
		if len(recorded) > 0 {
			result, err = recordedTransfer(recorded, req, senderID)
			return err
		}

		if !sender.active {
			return domain.ErrUserInactive
		}
		if !recipient.active {
			return domain.ErrRecipientNotFound
		}
		if err := sender.wallet.Debit(req.Amount); err != nil {
			return err
		}
		if err := recipient.wallet.Credit(req.Amount); err != nil {
			return err
		}

		for _, w := range []domain.Wallet{sender.wallet, recipient.wallet} {
			err := queries.UpdateWalletBalance(ctx, sqlcgen.UpdateWalletBalanceParams{
				ID:      w.ID,
				Balance: numericFromMoney(w.Balance),
			})
			if err != nil {
				return err
			}
		}
		out, err := createLedgerEntry(ctx, queries, sender.wallet, domain.TransactionTransferOut, req)
		if err != nil {
			return err
		}
		if _, err := createLedgerEntry(ctx, queries, recipient.wallet, domain.TransactionTransferIn, req); err != nil {
			return err
		}

		result, err = toDomainTransfer(out, recipient.wallet.ID)
		return err
	})
	if err != nil {
		return domain.Transfer{}, fmt.Errorf("transfer: %w", err)
	}
	return result, nil
}

// lockedWallet adalah wallet yang barisnya sudah dikunci di transaction ini.
type lockedWallet struct {
	wallet domain.Wallet
	active bool // status akun pemilik
}

// lockTransferWallets mengunci kedua wallet dengan UUID terkecil lebih dulu, lalu mengembalikannya
// sesuai peran. PostgreSQL membandingkan UUID per byte, sama dengan bytes.Compare.
func lockTransferWallets(ctx context.Context, queries *sqlcgen.Queries, senderID, recipientID uuid.UUID) (sender, recipient lockedWallet, err error) {
	order := [2]uuid.UUID{senderID, recipientID}
	if bytes.Compare(recipientID[:], senderID[:]) < 0 {
		order = [2]uuid.UUID{recipientID, senderID}
	}

	locked := make(map[uuid.UUID]lockedWallet, len(order))
	for _, id := range order {
		row, err := queries.LockWalletByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			// Wallet pengirim baru saja ditemukan dan wallet tidak pernah dihapus,
			// jadi yang tidak ada pasti wallet tujuan.
			return lockedWallet{}, lockedWallet{}, domain.ErrRecipientNotFound
		}
		if err != nil {
			return lockedWallet{}, lockedWallet{}, err
		}
		w, err := toDomainWallet(row.Wallet)
		if err != nil {
			return lockedWallet{}, lockedWallet{}, err
		}
		locked[id] = lockedWallet{wallet: w, active: row.IsActive}
	}
	return locked[senderID], locked[recipientID], nil
}

// createLedgerEntry menulis satu baris ledger berisi saldo wallet w setelah berubah.
func createLedgerEntry(ctx context.Context, queries *sqlcgen.Queries, w domain.Wallet, typ domain.TransactionType, req domain.TransferRequest) (sqlcgen.Transaction, error) {
	row, err := queries.CreateWalletTransaction(ctx, sqlcgen.CreateWalletTransactionParams{
		WalletID:     &w.ID,
		Type:         string(typ),
		Amount:       numericFromMoney(req.Amount),
		BalanceAfter: numericFromMoney(w.Balance),
		ReferenceID:  req.ReferenceID,
	})
	// Lapis terakhir: UNIQUE (reference_id, type) tetap menolak bila pengecekan di atas terlewati.
	if isUniqueViolation(err, "uq_transactions_reference_type") {
		return sqlcgen.Transaction{}, domain.ErrReferenceReused
	}
	return row, err
}

// recordedTransfer menyusun ulang transfer yang sudah tercatat dengan ReferenceID ini. Isinya
// wajib sama dengan req (pengirim, tujuan, nominal); selain itu ReferenceID dipakai untuk hal lain.
func recordedTransfer(rows []sqlcgen.Transaction, req domain.TransferRequest, senderID uuid.UUID) (domain.Transfer, error) {
	byType := make(map[domain.TransactionType]sqlcgen.Transaction, len(rows))
	for _, row := range rows {
		byType[domain.TransactionType(row.Type)] = row
	}
	out, hasOut := byType[domain.TransactionTransferOut]
	in, hasIn := byType[domain.TransactionTransferIn]
	if len(rows) != 2 || !hasOut || !hasIn || !ownedBy(out, senderID) || !ownedBy(in, req.RecipientWalletID) {
		return domain.Transfer{}, domain.ErrReferenceReused
	}

	transfer, err := toDomainTransfer(out, req.RecipientWalletID)
	if err != nil {
		return domain.Transfer{}, err
	}
	if transfer.Amount != req.Amount {
		return domain.Transfer{}, domain.ErrReferenceReused
	}
	return transfer, nil
}

func ownedBy(row sqlcgen.Transaction, walletID uuid.UUID) bool {
	return row.WalletID != nil && *row.WalletID == walletID
}

// toDomainTransfer menyusun hasil transfer dari baris transfer_out milik pengirim.
func toDomainTransfer(out sqlcgen.Transaction, recipientID uuid.UUID) (domain.Transfer, error) {
	if out.WalletID == nil {
		return domain.Transfer{}, fmt.Errorf("ledger entry %s has no wallet", out.ID)
	}
	amount, err := moneyFromNumeric(out.Amount)
	if err != nil {
		return domain.Transfer{}, fmt.Errorf("ledger entry %s amount: %w", out.ID, err)
	}
	balanceAfter, err := moneyFromNumeric(out.BalanceAfter)
	if err != nil {
		return domain.Transfer{}, fmt.Errorf("ledger entry %s balance after: %w", out.ID, err)
	}
	return domain.Transfer{
		ReferenceID:        out.ReferenceID,
		SenderWalletID:     *out.WalletID,
		RecipientWalletID:  recipientID,
		Amount:             amount,
		SenderBalanceAfter: balanceAfter,
		CreatedAt:          out.CreatedAt.UTC(),
	}, nil
}
