package wallet

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Batas jumlah baris per halaman riwayat.
const (
	defaultHistoryLimit = 20
	maxHistoryLimit     = 100
)

// cursorSeparator memisahkan waktu dan ID di dalam cursor. Tidak pernah muncul di RFC3339 maupun UUID.
const cursorSeparator = "_"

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
	// Limit adalah jumlah baris per halaman, 1 sampai maxHistoryLimit; kosong = defaultHistoryLimit.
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

	// Minta satu baris lebih: bila baris itu ada, berarti masih ada halaman berikutnya.
	// Cara ini tidak butuh query COUNT terpisah.
	limit := filter.Limit
	filter.Limit = limit + 1
	rows, err := s.wallets.ListWalletTransactions(ctx, userWallet.ID, filter)
	if err != nil {
		return TransactionPage{}, err
	}
	if len(rows) <= limit {
		return TransactionPage{Transactions: rows}, nil
	}
	rows = rows[:limit]
	last := rows[limit-1]
	return TransactionPage{
		Transactions: rows,
		NextCursor:   encodeCursor(domain.TransactionCursor{CreatedAt: last.CreatedAt, ID: last.ID}),
	}, nil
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

	f.Limit = defaultHistoryLimit
	if in.Limit != "" {
		// Atoi menolak spasi, pecahan, dan notasi ilmiah (" 20", "20.5", "1e2"); "+20" dan "020" dibaca 20.
		n, err := strconv.Atoi(in.Limit)
		if err != nil || n < 1 || n > maxHistoryLimit {
			return domain.TransactionFilter{}, domain.ErrInvalidPageLimit
		}
		f.Limit = n
	}

	if in.Cursor != "" {
		cursor, err := decodeCursor(in.Cursor)
		if err != nil {
			return domain.TransactionFilter{}, err
		}
		f.Cursor = &cursor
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

// encodeCursor mengubah posisi baris menjadi teks yang aman ditaruh di URL. Isinya tidak rahasia
// dan tidak perlu ditandatangani: cursor palsu hanya menggeser posisi di riwayat wallet sendiri,
// karena wallet selalu diambil dari access token. Base64 hanya supaya client tidak bergantung
// pada formatnya.
func encodeCursor(c domain.TransactionCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + cursorSeparator + c.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodeCursor adalah kebalikan encodeCursor. Teks apa pun yang bukan buatan encodeCursor
// menghasilkan domain.ErrInvalidCursor.
func decodeCursor(s string) (domain.TransactionCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return domain.TransactionCursor{}, domain.ErrInvalidCursor
	}
	ts, id, ok := strings.Cut(string(raw), cursorSeparator)
	if !ok {
		return domain.TransactionCursor{}, domain.ErrInvalidCursor
	}
	createdAt, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return domain.TransactionCursor{}, domain.ErrInvalidCursor
	}
	cursorID, err := uuid.Parse(id)
	if err != nil {
		return domain.TransactionCursor{}, domain.ErrInvalidCursor
	}
	return domain.TransactionCursor{CreatedAt: createdAt, ID: cursorID}, nil
}
