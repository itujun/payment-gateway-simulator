package wallet

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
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
	filter, err := parseHistoryFilter(in)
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

// parseHistoryFilter membaca filter teks dari client menjadi domain.TransactionFilter.
func parseHistoryFilter(in ListTransactionsInput) (domain.TransactionFilter, error) {
	var f domain.TransactionFilter
	for _, s := range in.Types {
		t := domain.TransactionType(s)
		if !t.Valid() {
			return domain.TransactionFilter{}, domain.ErrInvalidTransactionType
		}
		f.Types = append(f.Types, t)
	}

	var err error
	if f.From, err = parseTimeBound(in.From); err != nil {
		return domain.TransactionFilter{}, err
	}
	if f.To, err = parseTimeBound(in.To); err != nil {
		return domain.TransactionFilter{}, err
	}
	// Rentang [From, To) dengan From >= To pasti kosong: hampir pasti kesalahan client.
	if f.From != nil && f.To != nil && !f.From.Before(*f.To) {
		return domain.TransactionFilter{}, domain.ErrInvalidTimeRange
	}

	if f.Limit, err = keyset.ParseLimit(in.Limit); err != nil {
		return domain.TransactionFilter{}, err
	}
	if f.Cursor, err = keyset.ParseCursor(in.Cursor); err != nil {
		return domain.TransactionFilter{}, err
	}
	return f, nil
}

// parseTimeBound membaca satu batas waktu RFC3339. Teks kosong berarti tidak dibatasi (nil).
// Zona waktu wajib ada di teks (Z atau +07:00), jadi server tidak perlu menebak zona client.
func parseTimeBound(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil, domain.ErrInvalidTimeRange
	}
	return &t, nil
}
