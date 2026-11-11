package postgres

import (
	"context"
	"fmt"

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
