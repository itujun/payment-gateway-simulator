package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
)

// Helper ledger yang dipakai bersama oleh mutasi saldo wallet (transfer, top-up simulasi).

// createLedgerEntry menulis satu baris ledger berisi saldo wallet w setelah berubah.
func createLedgerEntry(ctx context.Context, queries *sqlcgen.Queries, w domain.Wallet, typ domain.TransactionType, amount domain.Money, referenceID uuid.UUID) (sqlcgen.Transaction, error) {
	row, err := queries.CreateWalletTransaction(ctx, sqlcgen.CreateWalletTransactionParams{
		WalletID:     &w.ID,
		Type:         string(typ),
		Amount:       numericFromMoney(amount),
		BalanceAfter: numericFromMoney(w.Balance),
		ReferenceID:  referenceID,
	})
	// Lapis terakhir: UNIQUE (reference_id, type) tetap menolak bila pengecekan sebelumnya terlewati.
	if isUniqueViolation(err, "uq_transactions_reference_type") {
		return sqlcgen.Transaction{}, domain.ErrReferenceReused
	}
	return row, err
}

func ownedBy(row sqlcgen.Transaction, walletID uuid.UUID) bool {
	return row.WalletID != nil && *row.WalletID == walletID
}

// walletEntry adalah baris ledger milik wallet user, dengan uang yang sudah dibaca menjadi Money.
type walletEntry struct {
	ReferenceID  uuid.UUID
	WalletID     uuid.UUID
	Amount       domain.Money
	BalanceAfter domain.Money
	CreatedAt    time.Time
}

// toWalletLedgerEntry membaca baris ledger milik wallet. Error bila baris itu milik merchant, atau
// uangnya tidak bisa diubah ke Money tanpa kehilangan nilai.
func toWalletLedgerEntry(row sqlcgen.Transaction) (walletEntry, error) {
	if row.WalletID == nil {
		return walletEntry{}, fmt.Errorf("ledger entry %s has no wallet", row.ID)
	}
	amount, err := moneyFromNumeric(row.Amount)
	if err != nil {
		return walletEntry{}, fmt.Errorf("ledger entry %s amount: %w", row.ID, err)
	}
	balanceAfter, err := moneyFromNumeric(row.BalanceAfter)
	if err != nil {
		return walletEntry{}, fmt.Errorf("ledger entry %s balance after: %w", row.ID, err)
	}
	return walletEntry{
		ReferenceID:  row.ReferenceID,
		WalletID:     *row.WalletID,
		Amount:       amount,
		BalanceAfter: balanceAfter,
		CreatedAt:    row.CreatedAt.UTC(),
	}, nil
}
