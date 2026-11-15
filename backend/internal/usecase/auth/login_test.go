package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// existingUser membuat akun aktif yang password-nya "rahasia123" (lihat fakeHasher).
func existingUser(role domain.Role) *domain.User {
	return &domain.User{
		ID:           uuid.New(),
		Email:        "juna@example.com",
		PasswordHash: "hashed:rahasia123",
		Role:         role,
		IsActive:     true,
	}
}

func TestLogin_IssuesTokensForValidCredentials(t *testing.T) {
	deps := newTestDeps()
	user := existingUser(domain.RoleMerchant)
	deps.users.existing = user
	service := deps.service()

	got, err := service.Login(context.Background(), "  Juna@Example.COM ", "rahasia123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if deps.users.email != "juna@example.com" {
		t.Errorf("looked up email %q, want normalized %q", deps.users.email, "juna@example.com")
	}
	if got.User.ID != user.ID {
		t.Errorf("user ID = %v, want %v", got.User.ID, user.ID)
	}
	// Role di access token harus role akun, karena dipakai RBAC di T1.5.
	if deps.tokens.userID != user.ID || deps.tokens.role != domain.RoleMerchant {
		t.Errorf("access token for %v/%q, want %v/%q", deps.tokens.userID, deps.tokens.role, user.ID, domain.RoleMerchant)
	}
	if got.AccessToken.Token != "access-token" || !got.AccessToken.ExpiresAt.Equal(testAccessExpiry) {
		t.Errorf("access token = %+v, want the token from the issuer", got.AccessToken)
	}
	if got.RefreshToken.Token != "pws_rt_test" {
		t.Errorf("refresh token = %q, want the plaintext token from the issuer", got.RefreshToken.Token)
	}

	// Yang disimpan hanya hash refresh token, milik user yang login.
	stored := deps.refreshTokens
	if stored.calls != 1 || stored.userID != user.ID || stored.tokenHash != "hash-of-pws_rt_test" ||
		!stored.expiresAt.Equal(testRefreshExpiry) {
		t.Errorf("stored refresh token = %+v, want hash and expiry of the issued token for the user", stored)
	}
}

func TestLogin_RejectsInvalidCredentials(t *testing.T) {
	tests := []struct {
		name     string
		email    string
		password string
		// wantVerify adalah jumlah Verify yang harus berjalan. Email tidak terdaftar tetap 1,
		// supaya waktunya sama dengan password salah.
		wantVerify int
	}{
		{name: "unknown email", email: "lain@example.com", password: "rahasia123", wantVerify: 1},
		{name: "empty email", email: "", password: "rahasia123", wantVerify: 1},
		{name: "wrong password", email: "juna@example.com", password: "salah12345", wantVerify: 1},
		{name: "empty password", email: "juna@example.com", password: "", wantVerify: 1},
		{name: "password too long", email: "juna@example.com", password: strings.Repeat("a1", 64) + "x", wantVerify: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := newTestDeps()
			deps.users.existing = existingUser(domain.RoleUser)
			service := deps.service()

			got, err := service.Login(context.Background(), tt.email, tt.password)
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Errorf("err = %v, want ErrInvalidCredentials", err)
			}
			if len(deps.hasher.verified) != tt.wantVerify {
				t.Errorf("Verify ran %d times, want %d", len(deps.hasher.verified), tt.wantVerify)
			}
			if deps.tokens.calls != 0 || deps.refreshTokens.calls != 0 || got.AccessToken.Token != "" {
				t.Error("tokens issued for invalid credentials")
			}
		})
	}
}

func TestLogin_UnknownEmailVerifiesAgainstDummyHash(t *testing.T) {
	deps := newTestDeps()
	service := deps.service()

	_, _ = service.Login(context.Background(), "lain@example.com", "rahasia123")

	// Hash palsu dibuat NewService lewat hasher yang sama, jadi biayanya sama dengan hash asli.
	if len(deps.hasher.verified) != 1 || deps.hasher.verified[0] != service.dummyHash {
		t.Errorf("verified %q, want only the dummy hash %q", deps.hasher.verified, service.dummyHash)
	}
}

func TestLogin_AcceptsPasswordsOutsideCurrentRules(t *testing.T) {
	tests := []struct {
		name     string
		password string
	}{
		// Akun lama bisa punya password yang tidak lolos aturan register sekarang.
		{name: "shorter than register minimum", password: "abc"},
		{name: "letters only", password: "rahasiaku"},
		// Batas panjang dihitung per karakter, sama seperti register: 128 karakter ini 192 byte.
		{name: "exactly 128 multi-byte characters", password: strings.Repeat("é1", 64)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := newTestDeps()
			user := existingUser(domain.RoleUser)
			user.PasswordHash = "hashed:" + tt.password
			deps.users.existing = user
			service := deps.service()

			if _, err := service.Login(context.Background(), "juna@example.com", tt.password); err != nil {
				t.Errorf("Login: %v", err)
			}
		})
	}
}

func TestLogin_DisabledAccount(t *testing.T) {
	tests := []struct {
		name     string
		password string
		wantErr  error
	}{
		{name: "correct password", password: "rahasia123", wantErr: ErrAccountDisabled},
		// Tanpa password benar, penyerang tidak boleh tahu bahwa akun ini ada tapi nonaktif.
		{name: "wrong password", password: "salah12345", wantErr: ErrInvalidCredentials},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := newTestDeps()
			user := existingUser(domain.RoleUser)
			user.IsActive = false
			deps.users.existing = user
			service := deps.service()

			_, err := service.Login(context.Background(), "juna@example.com", tt.password)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if deps.tokens.calls != 0 || deps.refreshTokens.calls != 0 {
				t.Error("tokens issued for a disabled account")
			}
		})
	}
}

func TestLogin_ReturnsUnexpectedErrors(t *testing.T) {
	errBoom := errors.New("boom")
	tests := []struct {
		name  string
		setup func(d *testDeps)
	}{
		{name: "user lookup fails", setup: func(d *testDeps) { d.users.err = errBoom }},
		{name: "stored hash is malformed", setup: func(d *testDeps) { d.hasher.verifyErr = errBoom }},
		{name: "access token fails", setup: func(d *testDeps) { d.tokens.accessErr = errBoom }},
		{name: "refresh token cannot be stored", setup: func(d *testDeps) { d.refreshTokens.err = errBoom }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := newTestDeps()
			deps.users.existing = existingUser(domain.RoleUser)
			tt.setup(deps)
			service := deps.service()

			got, err := service.Login(context.Background(), "juna@example.com", "rahasia123")
			// Error infrastruktur tidak boleh menyamar jadi "password salah": handler memetakannya ke 500.
			if !errors.Is(err, errBoom) || errors.Is(err, ErrInvalidCredentials) {
				t.Errorf("err = %v, want the unexpected error", err)
			}
			if got.AccessToken.Token != "" || got.RefreshToken.Token != "" {
				t.Error("tokens returned although login failed")
			}
		})
	}
}
