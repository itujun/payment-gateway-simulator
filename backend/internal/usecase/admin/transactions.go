package admin

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/ledgerfilter"
)

// Error validasi filter pemilik daftar transaksi. Handler memetakannya ke 400.
var (
	// ErrInvalidOwnerID berarti wallet_id atau merchant_id bukan UUID.
	ErrInvalidOwnerID = errors.New("admin: invalid owner id")
	// ErrConflictingOwnerFilter berarti wallet_id dan merchant_id dikirim bersamaan. Satu baris ledger
	// hanya punya satu pemilik, jadi gabungan keduanya pasti kosong: hampir pasti kesalahan client.
	ErrConflictingOwnerFilter = errors.New("admin: wallet_id and merchant_id are mutually exclusive")
)

// ListTransactionsInput adalah permintaan daftar transaksi. Semua filter masih berupa teks dari
// query string; teks kosong berarti tidak dikirim client.
type ListTransactionsInput struct {
	// AdminUserID selalu dari access token.
	AdminUserID uuid.UUID
	// WalletID atau MerchantID membatasi ke satu pemilik (ID dari daftar akun); paling banyak satu.
	WalletID   string
	MerchantID string
	// Filter jenis, waktu, limit, dan cursor; aturannya sama dengan riwayat wallet.
	ledgerfilter.Input
}

// TransactionPage adalah satu halaman daftar transaksi, terbaru lebih dulu.
type TransactionPage struct {
	Transactions []domain.AdminTransaction
	// NextCursor kosong berarti ini halaman terakhir.
	NextCursor string
}

// ListTransactions mengambil satu halaman ledger seluruh platform. Pemilik yang tidak dikenal
// menghasilkan halaman kosong, bukan error: filter hanya menyaring. Semua query diperiksa sebelum
// database disentuh. Hanya membaca, tanpa lock. Error:
//   - domain.ErrInvalidTransactionType, domain.ErrInvalidTimeRange, domain.ErrInvalidPageLimit,
//     domain.ErrInvalidCursor, ErrInvalidOwnerID, ErrConflictingOwnerFilter: query tidak sah.
//   - domain.ErrUserNotFound, domain.ErrUserInactive: akun admin pemanggil hilang atau nonaktif.
func (s *Service) ListTransactions(ctx context.Context, in ListTransactionsInput) (TransactionPage, error) {
	ledger, err := ledgerfilter.Parse(in.Input)
	if err != nil {
		return TransactionPage{}, err
	}
	filter := domain.AdminTransactionFilter{TransactionFilter: ledger}
	if filter.WalletID, err = parseOwnerID(in.WalletID); err != nil {
		return TransactionPage{}, err
	}
	if filter.MerchantID, err = parseOwnerID(in.MerchantID); err != nil {
		return TransactionPage{}, err
	}
	if filter.WalletID != nil && filter.MerchantID != nil {
		return TransactionPage{}, ErrConflictingOwnerFilter
	}

	if err := s.requireActiveAdmin(ctx, in.AdminUserID); err != nil {
		return TransactionPage{}, err
	}

	// Minta satu baris lebih supaya keyset.Page tahu masih ada halaman berikutnya.
	limit := filter.Limit
	filter.Limit = limit + 1
	rows, err := s.transactions.ListAdminTransactions(ctx, filter)
	if err != nil {
		return TransactionPage{}, err
	}
	rows, next := keyset.Page(rows, limit, func(t domain.AdminTransaction) domain.Cursor {
		return domain.Cursor{CreatedAt: t.CreatedAt, ID: t.ID}
	})
	return TransactionPage{Transactions: rows, NextCursor: next}, nil
}

// parseOwnerID membaca ID pemilik dari query string. Teks kosong berarti tidak dibatasi (nil).
func parseOwnerID(raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, ErrInvalidOwnerID
	}
	return &id, nil
}
