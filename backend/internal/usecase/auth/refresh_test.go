package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
)

func TestRefresh_RotatesToken(t *testing.T) {
	deps := newTestDeps()
	owner := existingUser(domain.RoleMerchant)
	deps.refreshTokens.owner = *owner
	service := deps.service()

	got, err := service.Refresh(context.Background(), "pws_rt_old")
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Yang dicari di database adalah hash token lama, bukan nilai aslinya.
	stored := deps.refreshTokens
	if stored.oldHash != token.HashRefreshToken("pws_rt_old") {
		t.Errorf("rotated hash %q, want the hash of the old token", stored.oldHash)
	}
	// Penggantinya disimpan dalam panggilan yang sama, juga hanya hash-nya.
	if stored.calls != 1 || stored.tokenHash != "hash-of-pws_rt_test" || !stored.expiresAt.Equal(testRefreshExpiry) {
		t.Errorf("stored refresh token = %+v, want hash and expiry of the new token", stored)
	}

	if got.User.ID != owner.ID {
		t.Errorf("user ID = %v, want %v", got.User.ID, owner.ID)
	}
	// Role diambil dari database, bukan dari access token lama, jadi perubahan role langsung berlaku.
	if deps.tokens.userID != owner.ID || deps.tokens.role != domain.RoleMerchant {
		t.Errorf("access token for %v/%q, want %v/%q", deps.tokens.userID, deps.tokens.role, owner.ID, domain.RoleMerchant)
	}
	if got.AccessToken.Token != "access-token" || got.RefreshToken.Token != "pws_rt_test" {
		t.Errorf("tokens = %q/%q, want the new tokens from the issuer", got.AccessToken.Token, got.RefreshToken.Token)
	}
}

func TestRefresh_Rejects(t *testing.T) {
	errBoom := errors.New("boom")
	tests := []struct {
		name    string
		repoErr error
		wantErr error
	}{
		{name: "unknown or expired token", repoErr: domain.ErrRefreshTokenNotFound, wantErr: ErrInvalidRefreshToken},
		{name: "reused token", repoErr: domain.ErrRefreshTokenReused, wantErr: ErrRefreshTokenReused},
		{name: "inactive account", repoErr: domain.ErrUserInactive, wantErr: ErrAccountDisabled},
		// Error infrastruktur tidak boleh menyamar jadi "token tidak valid": handler memetakannya ke 500.
		{name: "database fails", repoErr: errBoom, wantErr: errBoom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := newTestDeps()
			deps.refreshTokens.err = tt.repoErr
			service := deps.service()

			got, err := service.Refresh(context.Background(), "pws_rt_old")
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if deps.tokens.userID != uuid.Nil || got.AccessToken.Token != "" || got.RefreshToken.Token != "" {
				t.Error("tokens returned although refresh failed")
			}
		})
	}
}

func TestRefresh_AccessTokenFails(t *testing.T) {
	errBoom := errors.New("boom")
	deps := newTestDeps()
	deps.refreshTokens.owner = *existingUser(domain.RoleUser)
	deps.tokens.accessErr = errBoom
	service := deps.service()

	got, err := service.Refresh(context.Background(), "pws_rt_old")
	if !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want %v", err, errBoom)
	}
	if got.RefreshToken.Token != "" {
		t.Error("refresh token returned although refresh failed")
	}
}
