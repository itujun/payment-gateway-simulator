package domain

import (
	"time"

	"github.com/google/uuid"
)

// Wallet adalah dompet milik User ber-role user (relasi 1:1).
// Balance tidak pernah diubah tanpa mencatat baris Transaction di transaction yang sama.
type Wallet struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Balance   Money
	CreatedAt time.Time
	UpdatedAt time.Time
}
