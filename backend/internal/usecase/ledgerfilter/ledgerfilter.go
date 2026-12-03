// Package ledgerfilter berisi aturan bersama filter daftar ledger dari query string: jenis transaksi,
// rentang waktu, limit, dan cursor. Dipakai riwayat wallet (T1.17) dan daftar transaksi admin
// (T2.17d), supaya keduanya menerima dan menolak teks yang sama.
package ledgerfilter

import (
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

// Input adalah filter teks dari client; teks kosong berarti tidak dikirim.
type Input struct {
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

// Parse membaca filter teks menjadi domain.TransactionFilter. Error: domain.ErrInvalidTransactionType,
// domain.ErrInvalidTimeRange, domain.ErrInvalidPageLimit, atau domain.ErrInvalidCursor.
func Parse(in Input) (domain.TransactionFilter, error) {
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
