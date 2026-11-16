package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

func TestCurrentUser(t *testing.T) {
	active := existingUser(domain.RoleMerchant)
	disabled := existingUser(domain.RoleUser)
	disabled.IsActive = false
	errDB := errors.New("connection refused")

	tests := []struct {
		name     string
		existing *domain.User
		repoErr  error
		userID   uuid.UUID
		want     *domain.User
		wantErr  error
	}{
		{name: "active account", existing: active, userID: active.ID, want: active},
		{name: "unknown account", existing: active, userID: uuid.New(), wantErr: domain.ErrUserNotFound},
		{name: "disabled account", existing: disabled, userID: disabled.ID, wantErr: ErrAccountDisabled},
		// Gangguan database diteruskan apa adanya, tidak boleh menyamar jadi akun tidak ada.
		{name: "database error", existing: active, repoErr: errDB, userID: active.ID, wantErr: errDB},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := newTestDeps()
			deps.users.existing, deps.users.err = tt.existing, tt.repoErr

			got, err := deps.service().CurrentUser(context.Background(), tt.userID)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.want != nil && got != *tt.want {
				t.Errorf("user = %+v, want %+v", got, *tt.want)
			}
			if tt.want == nil && got != (domain.User{}) {
				t.Errorf("user = %+v, want zero value on error", got)
			}
		})
	}
}
