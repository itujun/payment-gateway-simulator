// Package keyset berisi aturan bersama daftar berhalaman dengan keyset pagination: urutan created_at
// lalu id menurun, cursor berupa posisi baris terakhir halaman sebelumnya, dan batas jumlah baris per
// halaman. Dipakai riwayat wallet (T1.17) dan daftar dashboard merchant (T2.16).
//
// Keyset dipilih daripada OFFSET: halaman berikutnya selalu mulai tepat setelah baris terakhir yang
// sudah dilihat, walau baris baru masuk di depan, dan database melompat lewat index tanpa membaca
// baris yang dilewati.
package keyset

import (
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Batas jumlah baris per halaman, sama untuk semua daftar.
const (
	DefaultLimit = 20
	MaxLimit     = 100
)

// separator memisahkan waktu dan ID di dalam cursor. Tidak pernah muncul di RFC3339 maupun UUID.
const separator = "_"

// ParseLimit membaca limit dari query string. Teks kosong berarti DefaultLimit. Selain bilangan bulat
// 1 sampai MaxLimit menghasilkan domain.ErrInvalidPageLimit.
func ParseLimit(raw string) (int, error) {
	if raw == "" {
		return DefaultLimit, nil
	}
	// Atoi menolak spasi, pecahan, dan notasi ilmiah (" 20", "20.5", "1e2"); "+20" dan "020" dibaca 20.
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > MaxLimit {
		return 0, domain.ErrInvalidPageLimit
	}
	return n, nil
}

// ParseCursor membaca cursor dari query string. Teks kosong berarti halaman pertama (nil).
func ParseCursor(raw string) (*domain.Cursor, error) {
	if raw == "" {
		return nil, nil
	}
	cursor, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	return &cursor, nil
}

// Page memotong hasil query yang diminta dengan limit + 1 baris. Bila baris tambahan itu ada, masih
// ada halaman berikutnya, dan cursor-nya adalah posisi baris terakhir yang dikembalikan. Cara ini tidak
// butuh query COUNT terpisah. Cursor kosong berarti halaman terakhir.
func Page[T any](rows []T, limit int, position func(T) domain.Cursor) ([]T, string) {
	if len(rows) <= limit {
		return rows, ""
	}
	rows = rows[:limit]
	return rows, Encode(position(rows[limit-1]))
}

// Encode mengubah posisi baris menjadi teks yang aman ditaruh di URL. Isinya tidak rahasia dan tidak
// perlu ditandatangani: cursor palsu hanya menggeser posisi di daftar milik pemanggil sendiri, karena
// pemiliknya selalu diambil dari access token. Base64 hanya supaya client tidak bergantung pada
// formatnya.
func Encode(c domain.Cursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + separator + c.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// Decode adalah kebalikan Encode. Teks apa pun yang bukan buatan Encode menghasilkan
// domain.ErrInvalidCursor.
func Decode(s string) (domain.Cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return domain.Cursor{}, domain.ErrInvalidCursor
	}
	ts, id, ok := strings.Cut(string(raw), separator)
	if !ok {
		return domain.Cursor{}, domain.ErrInvalidCursor
	}
	createdAt, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return domain.Cursor{}, domain.ErrInvalidCursor
	}
	cursorID, err := uuid.Parse(id)
	if err != nil {
		return domain.Cursor{}, domain.ErrInvalidCursor
	}
	return domain.Cursor{CreatedAt: createdAt, ID: cursorID}, nil
}
