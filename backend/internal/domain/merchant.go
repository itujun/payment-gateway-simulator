package domain

import (
	"time"

	"github.com/google/uuid"
)

// Merchant adalah profil bisnis milik User ber-role merchant (relasi 1:1).
type Merchant struct {
	ID                     uuid.UUID
	UserID                 uuid.UUID
	BusinessName           string
	APIKeyHash             string
	APIKeyPrefix           string
	WebhookSecretEncrypted string
	// CallbackURL bernilai nil sampai merchant mengaturnya dari dashboard.
	CallbackURL *string
	Balance     Money
	CreatedAt   time.Time
	UpdatedAt   time.Time
}
