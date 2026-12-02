package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Account adalah satu akun di daftar admin: data login tanpa password hash, beserta tempat saldonya.
// Role user punya Wallet, role merchant punya Merchant, dan admin tidak punya keduanya.
type Account struct {
	ID        uuid.UUID
	Email     string
	Role      Role
	IsActive  bool
	CreatedAt time.Time
	UpdatedAt time.Time
	Wallet    *AccountWallet
	Merchant  *AccountMerchant
}

// AccountWallet adalah wallet akun ber-role user, cukup untuk daftar admin.
type AccountWallet struct {
	ID      uuid.UUID
	Balance Money
}

// AccountMerchant adalah profil akun ber-role merchant, cukup untuk daftar admin.
type AccountMerchant struct {
	ID           uuid.UUID
	BusinessName string
	Balance      Money
}

// AccountFilter memilih akun di daftar admin.
type AccountFilter struct {
	// Role nil berarti semua role.
	Role *Role
	// EmailContains adalah potongan email yang sudah dinormalisasi, dicari apa adanya (% dan _ bukan
	// wildcard). Kosong berarti semua email.
	EmailContains string
	Page          PageFilter
}

// AccountRepository adalah akses admin ke semua akun. Terpisah dari UserRepository, yang dipakai
// alur login dan register untuk satu akun, supaya fake auth tidak perlu tahu soal panel admin.
// Implementasinya *postgres.UserRepository.
type AccountRepository interface {
	// ListAccounts membaca satu halaman akun yang cocok dengan filter, terbaru lebih dulu (created_at
	// lalu id, menurun), beserta wallet atau profil merchant masing-masing. Tanpa lock.
	ListAccounts(ctx context.Context, filter AccountFilter) ([]Account, error)
	// SetAccountActive mengaktifkan atau menonaktifkan akun user/merchant di bawah lock baris user.
	// Menonaktifkan juga mencabut semua refresh token akun itu di transaction yang sama.
	// Mengembalikan ErrUserNotFound bila akun tidak ada dan ErrAdminAccountProtected bila akun admin.
	SetAccountActive(ctx context.Context, userID uuid.UUID, active bool) (User, error)
}
