package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
)

// likeEscaper membuat potongan email dari admin dicari apa adanya oleh LIKE ... ESCAPE '\':
// tanpanya "budi_1" juga cocok dengan "budiX1", dan "%" cocok dengan semua email.
// Backslash di-escape lebih dulu supaya escape yang ditambahkan tidak ikut di-escape lagi.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// ListAccounts membaca satu halaman daftar akun admin.
func (r *UserRepository) ListAccounts(ctx context.Context, filter domain.AccountFilter) ([]domain.Account, error) {
	page := filter.Page
	// Limit selalu dari usecase. Nol atau negatif adalah bug pemanggil, bukan "tanpa batas".
	if page.Limit < 1 || page.Limit > math.MaxInt32 {
		return nil, fmt.Errorf("list accounts: invalid limit %d", page.Limit)
	}
	params := sqlcgen.ListAccountsParams{RowLimit: int32(page.Limit)}
	if filter.Role != nil {
		role := string(*filter.Role)
		params.Role = &role
	}
	if filter.EmailContains != "" {
		pattern := "%" + likeEscaper.Replace(filter.EmailContains) + "%"
		params.EmailPattern = &pattern
	}
	if page.Cursor != nil {
		params.BeforeCreatedAt = &page.Cursor.CreatedAt
		params.BeforeID = &page.Cursor.ID
	}

	rows, err := sqlcgen.New(r.pool).ListAccounts(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	accounts := make([]domain.Account, len(rows))
	for i, row := range rows {
		if accounts[i], err = toDomainAccount(row); err != nil {
			return nil, err
		}
	}
	return accounts, nil
}

// toDomainAccount menyalin satu baris daftar akun. Kolom wallet dan merchant datang dari LEFT JOIN,
// jadi ID nil berarti akun itu tidak punya wallet atau profil merchant.
func toDomainAccount(row sqlcgen.ListAccountsRow) (domain.Account, error) {
	account := domain.Account{
		ID:        row.ID,
		Email:     row.Email,
		Role:      domain.Role(row.Role),
		IsActive:  row.IsActive,
		CreatedAt: row.CreatedAt.UTC(),
		UpdatedAt: row.UpdatedAt.UTC(),
	}
	if row.WalletID != nil {
		balance, err := moneyFromNumeric(row.WalletBalance)
		if err != nil {
			return domain.Account{}, fmt.Errorf("wallet %s balance: %w", *row.WalletID, err)
		}
		account.Wallet = &domain.AccountWallet{ID: *row.WalletID, Balance: balance}
	}
	if row.MerchantID != nil {
		balance, err := moneyFromNumeric(row.MerchantBalance)
		if err != nil {
			return domain.Account{}, fmt.Errorf("merchant %s balance: %w", *row.MerchantID, err)
		}
		// business_name NOT NULL di tabel merchants: nil hanya mungkin bila tidak ada baris merchant.
		account.Merchant = &domain.AccountMerchant{ID: *row.MerchantID, BusinessName: *row.MerchantBusinessName, Balance: balance}
	}
	return account, nil
}

// SetAccountActive mengubah status akun dalam satu transaction: kunci baris user, tolak akun admin,
// simpan status, lalu (bila menonaktifkan) cabut semua refresh token. Urutan lock sama dengan refresh
// dan reuse detection (users -> refresh_tokens), jadi refresh yang sedang berjalan untuk akun ini
// selesai lebih dulu dan tokennya ikut tercabut, atau menunggu lalu menolak karena akun nonaktif.
func (r *UserRepository) SetAccountActive(ctx context.Context, userID uuid.UUID, active bool) (domain.User, error) {
	var updated sqlcgen.User
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		target, err := queries.LockUserByID(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrUserNotFound
		}
		if err != nil {
			return err
		}
		// Role dibaca dari baris yang sudah dikunci; role tidak pernah berubah, tetapi membacanya di
		// sini membuat penolakan dan perubahan berada di transaction yang sama.
		if domain.Role(target.Role) == domain.RoleAdmin {
			return domain.ErrAdminAccountProtected
		}

		updated, err = queries.SetUserActive(ctx, sqlcgen.SetUserActiveParams{ID: userID, IsActive: active})
		if err != nil {
			return err
		}
		if !active {
			// Tanpa ini refresh token akun nonaktif tetap tersimpan sebagai sah selama 7 hari.
			return queries.RevokeUserRefreshTokens(ctx, userID)
		}
		return nil
	})
	if errors.Is(err, domain.ErrUserNotFound) || errors.Is(err, domain.ErrAdminAccountProtected) {
		return domain.User{}, err
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("set account active: %w", err)
	}
	return toDomainUser(updated), nil
}
