package postgres

import (
	"context"
	"fmt"
	"math"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
)

// ListWalletTransactions membaca satu halaman riwayat wallet. Tanpa transaction dan lock: hanya
// membaca baris yang sudah di-COMMIT, dan ledger tidak pernah diubah.
func (r *WalletRepository) ListWalletTransactions(ctx context.Context, walletID uuid.UUID, f domain.TransactionFilter) ([]domain.Transaction, error) {
	// Limit selalu dari usecase. Nol atau negatif adalah bug pemanggil, bukan "tanpa batas".
	if f.Limit < 1 || f.Limit > math.MaxInt32 {
		return nil, fmt.Errorf("list wallet transactions: invalid limit %d", f.Limit)
	}
	params := sqlcgen.ListWalletTransactionsParams{
		WalletID:    walletID,
		CreatedFrom: f.From,
		CreatedTo:   f.To,
		RowLimit:    int32(f.Limit),
	}
	// Slice nil dikirim pgx sebagai NULL, yang di query berarti semua jenis.
	if len(f.Types) > 0 {
		params.Types = make([]string, len(f.Types))
		for i, t := range f.Types {
			params.Types[i] = string(t)
		}
	}
	if f.Cursor != nil {
		params.BeforeCreatedAt = &f.Cursor.CreatedAt
		params.BeforeID = &f.Cursor.ID
	}

	rows, err := sqlcgen.New(r.pool).ListWalletTransactions(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list wallet transactions: %w", err)
	}
	transactions := make([]domain.Transaction, len(rows))
	for i, row := range rows {
		if transactions[i], err = toDomainTransaction(row); err != nil {
			return nil, err
		}
	}
	return transactions, nil
}

// toDomainTransaction menyalin baris transactions ke entitas domain. Error hanya muncul bila
// uangnya tidak bisa diubah ke Money tanpa kehilangan nilai.
func toDomainTransaction(row sqlcgen.Transaction) (domain.Transaction, error) {
	amount, err := moneyFromNumeric(row.Amount)
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("transaction %s amount: %w", row.ID, err)
	}
	balanceAfter, err := moneyFromNumeric(row.BalanceAfter)
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("transaction %s balance after: %w", row.ID, err)
	}
	return domain.Transaction{
		ID:           row.ID,
		WalletID:     row.WalletID,
		MerchantID:   row.MerchantID,
		Type:         domain.TransactionType(row.Type),
		Amount:       amount,
		BalanceAfter: balanceAfter,
		ReferenceID:  row.ReferenceID,
		CreatedAt:    row.CreatedAt.UTC(),
	}, nil
}
