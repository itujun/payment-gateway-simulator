package admin

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

var testAdminID = uuid.MustParse("019a0000-0000-7000-8000-0000000000ad")

// fakeUsers hanya menjawab GetUserByID; admin nil berarti akun tidak ada. Interface ditanam supaya
// fake cukup menulis method yang dipakai usecase ini; method lain panic bila sampai terpanggil.
type fakeUsers struct {
	domain.UserRepository
	admin *domain.User
	err   error
	calls int
}

func (f *fakeUsers) GetUserByID(_ context.Context, id uuid.UUID) (domain.User, error) {
	f.calls++
	if f.err != nil {
		return domain.User{}, f.err
	}
	if f.admin == nil || f.admin.ID != id {
		return domain.User{}, domain.ErrUserNotFound
	}
	return *f.admin, nil
}

// fakeAccounts mencatat filter atau perubahan status yang diterima dan mengembalikan hasil yang diatur.
type fakeAccounts struct {
	filter *domain.AccountFilter
	rows   []domain.Account
	err    error

	setCalled bool
	setUserID uuid.UUID
	setActive bool
	setResult domain.User
	setErr    error
}

func (f *fakeAccounts) SetAccountActive(_ context.Context, userID uuid.UUID, active bool) (domain.User, error) {
	f.setCalled, f.setUserID, f.setActive = true, userID, active
	return f.setResult, f.setErr
}

func (f *fakeAccounts) ListAccounts(_ context.Context, filter domain.AccountFilter) ([]domain.Account, error) {
	f.filter = &filter
	return f.rows, f.err
}

func activeAdmin() *fakeUsers {
	return &fakeUsers{admin: &domain.User{ID: testAdminID, Role: domain.RoleAdmin, IsActive: true}}
}

// accountsAt membuat n akun dengan created_at menurun, seperti urutan dari repository.
func accountsAt(n int) []domain.Account {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	rows := make([]domain.Account, n)
	for i := range rows {
		rows[i] = domain.Account{ID: uuid.New(), Email: "a@x.id", Role: domain.RoleUser, CreatedAt: base.Add(-time.Duration(i) * time.Minute)}
	}
	return rows
}

func TestListAccounts(t *testing.T) {
	rows := accountsAt(3)
	accounts := &fakeAccounts{rows: rows}
	cursor := keyset.Encode(domain.Cursor{CreatedAt: time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC), ID: uuid.New()})

	page, err := NewService(activeAdmin(), accounts, nil, nil, nil).ListAccounts(context.Background(), ListAccountsInput{
		AdminUserID: testAdminID, Role: "merchant", Query: "  TOKO_ ", Limit: "2", Cursor: cursor,
	})
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}

	f := accounts.filter
	if f == nil {
		t.Fatal("repository was not called")
	}
	// Potongan email dinormalisasi seperti email tersimpan; escape LIKE urusan repository.
	if f.Role == nil || *f.Role != domain.RoleMerchant || f.EmailContains != "toko_" {
		t.Errorf("filter role = %v, email = %q, want merchant and %q", f.Role, f.EmailContains, "toko_")
	}
	wantCursor, _ := keyset.Decode(cursor)
	if f.Page.Limit != 3 || f.Page.Cursor == nil || *f.Page.Cursor != wantCursor {
		t.Errorf("page = %+v, want limit 3 (2 + 1) and the decoded cursor", f.Page)
	}
	// Baris ketiga hanya penanda halaman berikutnya, tidak ikut dikembalikan.
	if len(page.Accounts) != 2 || page.Accounts[1].ID != rows[1].ID {
		t.Errorf("accounts = %d, want the first 2 rows", len(page.Accounts))
	}
	if want := keyset.Encode(domain.Cursor{CreatedAt: rows[1].CreatedAt, ID: rows[1].ID}); page.NextCursor != want {
		t.Errorf("next cursor = %q, want the position of the last returned row", page.NextCursor)
	}
}

func TestListAccounts_Defaults(t *testing.T) {
	accounts := &fakeAccounts{rows: accountsAt(2)}

	page, err := NewService(activeAdmin(), accounts, nil, nil, nil).ListAccounts(context.Background(), ListAccountsInput{AdminUserID: testAdminID})
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	f := accounts.filter
	if f.Role != nil || f.EmailContains != "" || f.Page.Cursor != nil || f.Page.Limit != keyset.DefaultLimit+1 {
		t.Errorf("filter = %+v, want no role, no email, first page, default limit + 1", *f)
	}
	if len(page.Accounts) != 2 || page.NextCursor != "" {
		t.Errorf("page = %d accounts, cursor %q, want 2 and the last page", len(page.Accounts), page.NextCursor)
	}
}

// Query yang tidak sah ditolak sebelum akun admin maupun daftar dibaca.
func TestListAccounts_RejectsBeforeDatabase(t *testing.T) {
	tests := []struct {
		name    string
		in      ListAccountsInput
		wantErr error
	}{
		{"limit zero", ListAccountsInput{Limit: "0"}, domain.ErrInvalidPageLimit},
		{"limit too big", ListAccountsInput{Limit: "101"}, domain.ErrInvalidPageLimit},
		{"broken cursor", ListAccountsInput{Cursor: "bukan-cursor"}, domain.ErrInvalidCursor},
		{"unknown role", ListAccountsInput{Role: "superadmin"}, ErrInvalidRoleFilter},
		// Role dibandingkan persis, seperti nilai di kolom users.role.
		{"uppercase role", ListAccountsInput{Role: "USER"}, ErrInvalidRoleFilter},
		{"query too long", ListAccountsInput{Query: strings.Repeat("a", 255)}, ErrInvalidEmailQuery},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			users, accounts := activeAdmin(), &fakeAccounts{}
			tt.in.AdminUserID = testAdminID

			_, err := NewService(users, accounts, nil, nil, nil).ListAccounts(context.Background(), tt.in)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if users.calls != 0 || accounts.filter != nil {
				t.Errorf("database read (users %d, accounts %v), want none", users.calls, accounts.filter != nil)
			}
		})
	}
}

// Potongan sepanjang email terpanjang yang sah masih diterima; panjang dihitung per karakter.
func TestListAccounts_AcceptsLongestQuery(t *testing.T) {
	_, err := NewService(activeAdmin(), &fakeAccounts{}, nil, nil, nil).ListAccounts(context.Background(), ListAccountsInput{
		AdminUserID: testAdminID, Query: strings.Repeat("é", 254),
	})
	if err != nil {
		t.Errorf("ListAccounts: %v", err)
	}
}

func TestListAccounts_AdminChecks(t *testing.T) {
	dbErr := errors.New("connection refused")
	tests := []struct {
		name    string
		users   *fakeUsers
		wantErr error
	}{
		{"admin deleted", &fakeUsers{}, domain.ErrUserNotFound},
		{"admin disabled", &fakeUsers{admin: &domain.User{ID: testAdminID, Role: domain.RoleAdmin}}, domain.ErrUserInactive},
		{"database down", &fakeUsers{err: dbErr}, dbErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accounts := &fakeAccounts{rows: accountsAt(1)}

			_, err := NewService(tt.users, accounts, nil, nil, nil).ListAccounts(context.Background(), ListAccountsInput{AdminUserID: testAdminID})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if accounts.filter != nil {
				t.Error("accounts were listed for an admin that failed the check")
			}
		})
	}
}

func TestListAccounts_RepositoryError(t *testing.T) {
	dbErr := errors.New("connection refused")

	_, err := NewService(activeAdmin(), &fakeAccounts{err: dbErr}, nil, nil, nil).ListAccounts(context.Background(), ListAccountsInput{AdminUserID: testAdminID})
	if !errors.Is(err, dbErr) {
		t.Errorf("err = %v, want %v", err, dbErr)
	}
}
