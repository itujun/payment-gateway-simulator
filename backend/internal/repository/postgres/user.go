package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres/sqlcgen"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Nama constraint UNIQUE email yang dibuat otomatis oleh PostgreSQL (000001_create_users).
const constraintUsersEmail = "users_email_key"

// UserRepository mengimplementasikan domain.UserRepository dengan query hasil sqlc.
type UserRepository struct {
	pool *pgxpool.Pool
}

// NewUserRepository membuat UserRepository di atas pool yang sudah terhubung.
func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{pool: pool}
}

// CreateUserWithWallet menjalankan dua INSERT dalam satu transaction.
// pgx.BeginFunc melakukan COMMIT bila fungsi mengembalikan nil, dan ROLLBACK bila error,
// jadi tidak ada user tanpa wallet walaupun INSERT kedua gagal.
func (r *UserRepository) CreateUserWithWallet(ctx context.Context, email, passwordHash string) (domain.User, error) {
	var created sqlcgen.User
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		user, err := queries.CreateUser(ctx, sqlcgen.CreateUserParams{
			Email:        email,
			PasswordHash: passwordHash,
			Role:         string(domain.RoleUser),
		})
		if err != nil {
			return err
		}
		created = user

		// Induk (users) dibuat lebih dulu, baru anak ber-FK (wallets).
		return queries.CreateWallet(ctx, user.ID)
	})
	if isUniqueViolation(err, constraintUsersEmail) {
		return domain.User{}, domain.ErrEmailAlreadyExists
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("create user with wallet: %w", err)
	}
	return toDomainUser(created), nil
}

// CreateUserWithMerchant sama seperti CreateUserWithWallet, tapi pasangan user-nya baris merchants.
// Merchant tidak punya wallet: saldonya disimpan di kolom merchants.balance.
func (r *UserRepository) CreateUserWithMerchant(ctx context.Context, email, passwordHash string, merchant domain.Merchant) (domain.User, domain.Merchant, error) {
	var (
		createdUser     sqlcgen.User
		createdMerchant domain.Merchant
	)
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := sqlcgen.New(tx)

		user, err := queries.CreateUser(ctx, sqlcgen.CreateUserParams{
			Email:        email,
			PasswordHash: passwordHash,
			Role:         string(domain.RoleMerchant),
		})
		if err != nil {
			return err
		}
		createdUser = user

		row, err := queries.CreateMerchant(ctx, sqlcgen.CreateMerchantParams{
			UserID:                 user.ID,
			BusinessName:           merchant.BusinessName,
			APIKeyHash:             merchant.APIKeyHash,
			APIKeyPrefix:           merchant.APIKeyPrefix,
			WebhookSecretEncrypted: merchant.WebhookSecretEncrypted,
		})
		if err != nil {
			return err
		}
		// Dikonversi di dalam transaction: bila saldo tidak bisa dibaca, pendaftaran ikut di-ROLLBACK.
		createdMerchant, err = toDomainMerchant(row)
		return err
	})
	if isUniqueViolation(err, constraintUsersEmail) {
		return domain.User{}, domain.Merchant{}, domain.ErrEmailAlreadyExists
	}
	if err != nil {
		return domain.User{}, domain.Merchant{}, fmt.Errorf("create user with merchant: %w", err)
	}
	return toDomainUser(createdUser), createdMerchant, nil
}

// CreateAdmin cukup satu INSERT, jadi tidak butuh transaction: admin tidak punya baris anak.
func (r *UserRepository) CreateAdmin(ctx context.Context, email, passwordHash string) (domain.User, error) {
	user, err := sqlcgen.New(r.pool).CreateUser(ctx, sqlcgen.CreateUserParams{
		Email:        email,
		PasswordHash: passwordHash,
		Role:         string(domain.RoleAdmin),
	})
	if isUniqueViolation(err, constraintUsersEmail) {
		return domain.User{}, domain.ErrEmailAlreadyExists
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("create admin: %w", err)
	}
	return toDomainUser(user), nil
}

// GetUserByEmail mencari satu user. pgx.ErrNoRows diterjemahkan ke error domain,
// supaya usecase tidak perlu tahu soal pgx.
func (r *UserRepository) GetUserByEmail(ctx context.Context, email string) (domain.User, error) {
	user, err := sqlcgen.New(r.pool).GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, domain.ErrUserNotFound
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("get user by email: %w", err)
	}
	return toDomainUser(user), nil
}

// GetUserByID sama seperti GetUserByEmail, tapi mencari lewat primary key.
func (r *UserRepository) GetUserByID(ctx context.Context, id uuid.UUID) (domain.User, error) {
	user, err := sqlcgen.New(r.pool).GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, domain.ErrUserNotFound
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("get user by id: %w", err)
	}
	return toDomainUser(user), nil
}

// toDomainUser menyalin baris sqlc ke entitas domain. Waktu diubah ke UTC,
// karena pgx mengembalikan timestamptz dalam zona lokal mesin.
func toDomainUser(u sqlcgen.User) domain.User {
	return domain.User{
		ID:           u.ID,
		Email:        u.Email,
		PasswordHash: u.PasswordHash,
		Role:         domain.Role(u.Role),
		IsActive:     u.IsActive,
		CreatedAt:    u.CreatedAt.UTC(),
		UpdatedAt:    u.UpdatedAt.UTC(),
	}
}

// toDomainMerchant menyalin baris merchants ke entitas domain. Error hanya muncul bila
// balance tidak bisa diubah ke Money tanpa kehilangan nilai.
func toDomainMerchant(m sqlcgen.Merchant) (domain.Merchant, error) {
	balance, err := moneyFromNumeric(m.Balance)
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("merchant %s balance: %w", m.ID, err)
	}
	return domain.Merchant{
		ID:                     m.ID,
		UserID:                 m.UserID,
		BusinessName:           m.BusinessName,
		APIKeyHash:             m.APIKeyHash,
		APIKeyPrefix:           m.APIKeyPrefix,
		WebhookSecretEncrypted: m.WebhookSecretEncrypted,
		CallbackURL:            m.CallbackURL,
		Balance:                balance,
		CreatedAt:              m.CreatedAt.UTC(),
		UpdatedAt:              m.UpdatedAt.UTC(),
	}, nil
}
