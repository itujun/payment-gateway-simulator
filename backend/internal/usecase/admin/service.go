// Package admin berisi logika bisnis panel admin: melihat dan mengelola akun, transaksi, dan webhook
// seluruh platform. Semua method dipanggil dari route yang sudah dijaga RequireRole(admin).
package admin

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

// maxEmailQueryLength sama dengan panjang email terpanjang yang bisa terdaftar (RFC 5321):
// potongan yang lebih panjang pasti tidak cocok dengan akun mana pun.
const maxEmailQueryLength = 254

// Error validasi query daftar akun. Handler memetakannya ke 400.
var (
	ErrInvalidRoleFilter = errors.New("admin: invalid role filter")
	ErrInvalidEmailQuery = errors.New("admin: invalid email query")
)

// Notifier dibunyikan setelah sesuatu terjadi, tanpa menunggu. Di production diisi signal worker
// webhook (*worker.Signal).
type Notifier interface {
	Notify()
}

// Service menjalankan aksi panel admin.
type Service struct {
	users        domain.UserRepository
	accounts     domain.AccountRepository
	transactions domain.AdminTransactionRepository
	webhooks     domain.AdminWebhookRepository
	// retried dibunyikan setelah event dijadwalkan ulang, supaya worker webhook langsung mengirim.
	// Boleh nil (mis. test alur yang tidak menjalankan worker).
	retried Notifier
}

// NewService membuat Service. Di production users dan accounts diisi *postgres.UserRepository,
// transactions diisi *postgres.WalletRepository, webhooks diisi *postgres.WebhookRepository, dan
// retried diisi signal worker webhook yang sama dengan checkout dan refund.
func NewService(users domain.UserRepository, accounts domain.AccountRepository, transactions domain.AdminTransactionRepository, webhooks domain.AdminWebhookRepository, retried Notifier) *Service {
	return &Service{users: users, accounts: accounts, transactions: transactions, webhooks: webhooks, retried: retried}
}

// ListAccountsInput adalah permintaan daftar akun. Semua filter masih berupa teks dari query string;
// teks kosong berarti tidak dikirim client.
type ListAccountsInput struct {
	// AdminUserID selalu dari access token.
	AdminUserID uuid.UUID
	// Role membatasi ke satu role (user, merchant, atau admin); kosong = semua role.
	Role string
	// Query adalah potongan email, tidak peka huruf besar-kecil; kosong = semua email.
	Query string
	// Limit adalah jumlah akun per halaman, 1 sampai keyset.MaxLimit; kosong = keyset.DefaultLimit.
	Limit string
	// Cursor adalah NextCursor dari halaman sebelumnya; kosong = halaman pertama.
	Cursor string
}

// AccountPage adalah satu halaman daftar akun, terbaru lebih dulu.
type AccountPage struct {
	Accounts []domain.Account
	// NextCursor kosong berarti ini halaman terakhir.
	NextCursor string
}

// ListAccounts mengambil satu halaman akun seluruh platform. Semua query diperiksa sebelum database
// disentuh. Hanya membaca, tanpa lock. Error:
//   - domain.ErrInvalidPageLimit, domain.ErrInvalidCursor, ErrInvalidRoleFilter,
//     ErrInvalidEmailQuery: query dari client tidak sah.
//   - domain.ErrUserNotFound, domain.ErrUserInactive: akun admin pemanggil hilang atau nonaktif.
func (s *Service) ListAccounts(ctx context.Context, in ListAccountsInput) (AccountPage, error) {
	limit, err := keyset.ParseLimit(in.Limit)
	if err != nil {
		return AccountPage{}, err
	}
	cursor, err := keyset.ParseCursor(in.Cursor)
	if err != nil {
		return AccountPage{}, err
	}
	filter := domain.AccountFilter{
		// Email tersimpan dalam huruf kecil, jadi potongannya dinormalisasi dengan aturan yang sama.
		EmailContains: domain.NormalizeEmail(in.Query),
		// Satu baris lebih supaya keyset.Page tahu masih ada halaman berikutnya.
		Page: domain.PageFilter{Cursor: cursor, Limit: limit + 1},
	}
	if utf8.RuneCountInString(filter.EmailContains) > maxEmailQueryLength {
		return AccountPage{}, ErrInvalidEmailQuery
	}
	if in.Role != "" {
		role := domain.Role(in.Role)
		if !role.Valid() {
			return AccountPage{}, ErrInvalidRoleFilter
		}
		filter.Role = &role
	}
	if err := s.requireActiveAdmin(ctx, in.AdminUserID); err != nil {
		return AccountPage{}, err
	}

	rows, err := s.accounts.ListAccounts(ctx, filter)
	if err != nil {
		return AccountPage{}, err
	}
	rows, next := keyset.Page(rows, limit, func(a domain.Account) domain.Cursor {
		return domain.Cursor{CreatedAt: a.CreatedAt, ID: a.ID}
	})
	return AccountPage{Accounts: rows, NextCursor: next}, nil
}

// requireActiveAdmin membaca ulang akun admin pemanggil. Access token berlaku 15 menit dan tidak
// tahu bila akunnya dinonaktifkan sesudah login; panel admin melihat seluruh platform, jadi status
// terbaru diambil dari database di setiap request, sama dengan /me.
func (s *Service) requireActiveAdmin(ctx context.Context, adminUserID uuid.UUID) error {
	admin, err := s.users.GetUserByID(ctx, adminUserID)
	if err != nil {
		return err
	}
	if !admin.IsActive {
		return domain.ErrUserInactive
	}
	return nil
}
