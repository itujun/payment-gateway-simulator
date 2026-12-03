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
	params.Types = typeNames(f.Types)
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

// ListAdminTransactions membaca satu halaman ledger seluruh platform untuk panel admin. Sama dengan
// riwayat wallet: tanpa transaction dan lock, karena ledger tidak pernah diubah.
func (r *WalletRepository) ListAdminTransactions(ctx context.Context, f domain.AdminTransactionFilter) ([]domain.AdminTransaction, error) {
	// Limit selalu dari usecase. Nol atau negatif adalah bug pemanggil, bukan "tanpa batas".
	if f.Limit < 1 || f.Limit > math.MaxInt32 {
		return nil, fmt.Errorf("list admin transactions: invalid limit %d", f.Limit)
	}
	params := sqlcgen.ListAdminTransactionsParams{
		WalletID:    f.WalletID,
		MerchantID:  f.MerchantID,
		Types:       typeNames(f.Types),
		CreatedFrom: f.From,
		CreatedTo:   f.To,
		RowLimit:    int32(f.Limit),
	}
	if f.Cursor != nil {
		params.BeforeCreatedAt = &f.Cursor.CreatedAt
		params.BeforeID = &f.Cursor.ID
	}

	rows, err := sqlcgen.New(r.pool).ListAdminTransactions(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list admin transactions: %w", err)
	}
	transactions := make([]domain.AdminTransaction, len(rows))
	for i, row := range rows {
		t, err := toDomainTransaction(row.Transaction)
		if err != nil {
			return nil, err
		}
		transactions[i] = domain.AdminTransaction{Transaction: t, OwnerEmail: row.OwnerEmail}
	}
	return transactions, nil
}

// typeNames mengubah filter jenis menjadi teks untuk query. Filter kosong menjadi slice nil, yang
// dikirim pgx sebagai NULL dan di query berarti semua jenis.
func typeNames(types []domain.TransactionType) []string {
	if len(types) == 0 {
		return nil
	}
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = string(t)
	}
	return names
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
		ID:               row.ID,
		WalletID:         row.WalletID,
		MerchantID:       row.MerchantID,
		Type:             domain.TransactionType(row.Type),
		Amount:           amount,
		BalanceAfter:     balanceAfter,
		ReferenceID:      row.ReferenceID,
		PaymentRequestID: row.PaymentRequestID,
		CreatedAt:        row.CreatedAt.UTC(),
	}, nil
}
