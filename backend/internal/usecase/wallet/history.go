package wallet

import (
	"context"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/ledgerfilter"
)

// ListTransactionsInput adalah permintaan riwayat dari handler. Semua filter masih berupa teks dari
// query string; teks kosong berarti tidak dikirim client.
type ListTransactionsInput struct {
	// UserID selalu dari access token, jadi user hanya bisa melihat riwayat wallet-nya sendiri.
	UserID uuid.UUID
	// Types kosong berarti semua jenis. Beberapa jenis digabung dengan "atau".
	Types []string
	// From dan To adalah timestamp RFC3339, rentang [From, To).
	From string
	To   string
	// Limit adalah jumlah baris per halaman, 1 sampai keyset.MaxLimit; kosong = keyset.DefaultLimit.
	Limit string
	// Cursor adalah NextCursor dari halaman sebelumnya; kosong = halaman pertama.
	Cursor string
}

// TransactionPage adalah satu halaman riwayat, terbaru lebih dulu.
type TransactionPage struct {
	Transactions []domain.Transaction
	// NextCursor kosong berarti ini halaman terakhir.
	NextCursor string
}

// ListTransactions mengambil satu halaman riwayat wallet milik in.UserID. Semua filter diperiksa
// sebelum database disentuh. Error:
//   - domain.ErrInvalidTransactionType, domain.ErrInvalidTimeRange, domain.ErrInvalidPageLimit,
//     domain.ErrInvalidCursor: filter dari client tidak sah.
//   - error dari GetWalletByUserID diteruskan apa adanya (ErrWalletNotFound, ErrUserInactive).
func (s *Service) ListTransactions(ctx context.Context, in ListTransactionsInput) (TransactionPage, error) {
	// Aturan filter sama dengan daftar transaksi admin, jadi dibaca lewat paket bersama.
	filter, err := ledgerfilter.Parse(ledgerfilter.Input{
		Types: in.Types, From: in.From, To: in.To, Limit: in.Limit, Cursor: in.Cursor,
	})
	if err != nil {
		return TransactionPage{}, err
	}
	userWallet, err := s.wallets.GetWalletByUserID(ctx, in.UserID)
	if err != nil {
		return TransactionPage{}, err
	}

	// Minta satu baris lebih supaya keyset.Page tahu masih ada halaman berikutnya.
	limit := filter.Limit
	filter.Limit = limit + 1
	rows, err := s.wallets.ListWalletTransactions(ctx, userWallet.ID, filter)
	if err != nil {
		return TransactionPage{}, err
	}
	rows, next := keyset.Page(rows, limit, func(t domain.Transaction) domain.Cursor {
		return domain.Cursor{CreatedAt: t.CreatedAt, ID: t.ID}
	})
	return TransactionPage{Transactions: rows, NextCursor: next}, nil
}
