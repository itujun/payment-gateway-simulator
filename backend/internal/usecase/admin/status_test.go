package admin

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

var testTargetID = uuid.MustParse("019a0000-0000-7000-8000-000000000b0d")

func TestSetAccountStatus(t *testing.T) {
	for _, active := range []bool{false, true} {
		t.Run(fmt.Sprintf("active=%v", active), func(t *testing.T) {
			want := domain.User{ID: testTargetID, Email: "budi@example.com", Role: domain.RoleUser, IsActive: active}
			accounts := &fakeAccounts{setResult: want}

			got, err := NewService(activeAdmin(), accounts, nil, nil, nil).SetAccountStatus(context.Background(), SetAccountStatusInput{
				AdminUserID: testAdminID, TargetUserID: testTargetID, IsActive: active,
			})
			if err != nil {
				t.Fatalf("SetAccountStatus: %v", err)
			}
			if got != want {
				t.Errorf("user = %+v, want %+v", got, want)
			}
			// Target dari path, bukan admin pemanggil; status diteruskan apa adanya.
			if accounts.setUserID != testTargetID || accounts.setActive != active {
				t.Errorf("repository got (%s, %v), want (%s, %v)", accounts.setUserID, accounts.setActive, testTargetID, active)
			}
		})
	}
}

// Admin pemanggil diperiksa lebih dulu: admin hilang atau nonaktif tidak boleh mengubah akun lain.
func TestSetAccountStatus_AdminChecks(t *testing.T) {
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
			accounts := &fakeAccounts{}

			_, err := NewService(tt.users, accounts, nil, nil, nil).SetAccountStatus(context.Background(), SetAccountStatusInput{
				AdminUserID: testAdminID, TargetUserID: testTargetID,
			})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if accounts.setCalled {
				t.Error("account status changed by an admin that failed the check")
			}
		})
	}
}

func TestSetAccountStatus_RepositoryErrors(t *testing.T) {
	dbErr := errors.New("connection refused")
	tests := []struct {
		name    string
		repoErr error
		wantErr error
		notErr  error
	}{
		// Target hilang = 404, jadi tidak boleh terbaca sebagai admin pemanggil yang hilang (401).
		{"target missing", fmt.Errorf("set: %w", domain.ErrUserNotFound), ErrAccountNotFound, domain.ErrUserNotFound},
		{"target is admin", domain.ErrAdminAccountProtected, domain.ErrAdminAccountProtected, nil},
		{"database down", dbErr, dbErr, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewService(activeAdmin(), &fakeAccounts{setErr: tt.repoErr}, nil, nil, nil).SetAccountStatus(context.Background(), SetAccountStatusInput{
				AdminUserID: testAdminID, TargetUserID: testTargetID,
			})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.notErr != nil && errors.Is(err, tt.notErr) {
				t.Errorf("err = %v also matches %v", err, tt.notErr)
			}
		})
	}
}
