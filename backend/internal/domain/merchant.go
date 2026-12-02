package domain

import (
	"context"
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

// Credit menambah saldo merchant sebesar amount (pembayaran invoice yang diterima). Aturannya sama
// dengan Wallet.Credit: ErrInvalidAmount bila amount tidak lebih dari nol, ErrBalanceLimitExceeded
// bila hasilnya melewati MaxMoney. Saldo tidak berubah bila ada error.
func (m *Merchant) Credit(amount Money) error {
	balance, err := addToBalance(m.Balance, amount)
	if err != nil {
		return err
	}
	m.Balance = balance
	return nil
}

// Debit mengurangi saldo merchant sebesar amount (refund ke wallet pembayar). Aturannya sama dengan
// Wallet.Debit: ErrInvalidAmount bila amount tidak lebih dari nol, ErrInsufficientBalance bila
// saldo kurang. Saldo tidak berubah bila ada error.
func (m *Merchant) Debit(amount Money) error {
	balance, err := subtractFromBalance(m.Balance, amount)
	if err != nil {
		return err
	}
	m.Balance = balance
	return nil
}

// MerchantCredentials adalah kredensial baru milik merchant.
// APIKey hanya ditampilkan sekali ke merchant dan tidak pernah disimpan;
// database hanya menyimpan hash, prefix, dan webhook secret yang terenkripsi.
type MerchantCredentials struct {
	APIKey                 string
	APIKeyHash             string
	APIKeyPrefix           string
	WebhookSecretEncrypted string
}

// APIKey adalah API key baru beserta bentuk yang disimpan. Plaintext hanya ditampilkan sekali ke
// merchant dan tidak pernah disimpan; database hanya menyimpan Hash dan Prefix.
type APIKey struct {
	Plaintext string
	Hash      string
	Prefix    string
}

// MerchantRepository membaca dan mengubah profil merchant.
type MerchantRepository interface {
	// GetMerchantByAPIKeyHash mencari merchant pemilik API key lewat hash-nya. Error yang mungkin:
	//   - ErrMerchantNotFound: tidak ada key dengan hash itu (salah, atau sudah dirotasi).
	//   - ErrUserInactive: akun pemilik merchant sudah dinonaktifkan.
	GetMerchantByAPIKeyHash(ctx context.Context, hash string) (Merchant, error)

	// GetMerchantByUserID mencari merchant milik akun userID. Error yang mungkin:
	//   - ErrMerchantNotFound: akun tidak ada, atau bukan role merchant.
	//   - ErrUserInactive: akun pemilik merchant sudah dinonaktifkan.
	GetMerchantByUserID(ctx context.Context, userID uuid.UUID) (Merchant, error)

	// UpdateMerchantAPIKey mengganti hash dan prefix API key milik merchant akun userID. Hash lama
	// langsung hilang, jadi key lama ditolak sejak COMMIT. Error yang mungkin:
	//   - ErrMerchantNotFound: akun tidak ada, atau bukan role merchant.
	//   - ErrUserInactive: akun pemilik merchant sudah dinonaktifkan (key tidak diganti).
	UpdateMerchantAPIKey(ctx context.Context, userID uuid.UUID, hash, prefix string) error

	// UpdateMerchantCallbackURL mengganti callback default merchant akun userID dengan url yang sudah
	// divalidasi usecase, lalu mengembalikan profil setelah diubah. Invoice yang sudah ada tetap
	// memakai callback-nya sendiri. Error yang mungkin:
	//   - ErrMerchantNotFound: akun tidak ada, atau bukan role merchant.
	//   - ErrUserInactive: akun pemilik merchant sudah dinonaktifkan (callback tidak diganti).
	UpdateMerchantCallbackURL(ctx context.Context, userID uuid.UUID, url string) (Merchant, error)
}
