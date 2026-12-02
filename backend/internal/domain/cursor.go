package domain

import (
	"time"

	"github.com/google/uuid"
)

// Cursor adalah posisi satu baris dalam daftar berhalaman yang diurutkan created_at lalu id, menurun
// (terbaru lebih dulu). Dipakai riwayat wallet dan daftar dashboard merchant. ID ikut dipakai karena
// beberapa baris bisa punya created_at yang sama.
type Cursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// PageFilter memilih satu halaman daftar yang diurutkan seperti Cursor.
type PageFilter struct {
	// Cursor nil berarti halaman pertama. Selain itu hanya baris yang lebih lama dari Cursor.
	Cursor *Cursor
	// Limit adalah jumlah baris maksimal, selalu lebih dari nol.
	Limit int
}
