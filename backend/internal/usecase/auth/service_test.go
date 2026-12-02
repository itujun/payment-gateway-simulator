package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
)

// fakeUserRepository mencatat argumen yang diterima dan mengembalikan err yang disiapkan.
// existing adalah akun yang dikembalikan GetUserByEmail dan GetUserByID; nil berarti belum terdaftar.
type fakeUserRepository struct {
	calls        int
	email        string
	passwordHash string
	merchant     domain.Merchant
	existing     *domain.User
	err          error
}

func (f *fakeUserRepository) CreateUserWithWallet(_ context.Context, email, passwordHash string) (domain.User, error) {
	f.calls++
	f.email, f.passwordHash = email, passwordHash
	if f.err != nil {
		return domain.User{}, f.err
	}
	return domain.User{ID: uuid.New(), Email: email, PasswordHash: passwordHash, Role: domain.RoleUser}, nil
}

func (f *fakeUserRepository) CreateUserWithMerchant(
	_ context.Context, email, passwordHash string, merchant domain.Merchant,
) (domain.User, domain.Merchant, error) {
	f.calls++
	f.email, f.passwordHash, f.merchant = email, passwordHash, merchant
	if f.err != nil {
		return domain.User{}, domain.Merchant{}, f.err
	}
	user := domain.User{ID: uuid.New(), Email: email, PasswordHash: passwordHash, Role: domain.RoleMerchant}
	merchant.ID, merchant.UserID = uuid.New(), user.ID
	return user, merchant, nil
}

func (f *fakeUserRepository) CreateAdmin(_ context.Context, email, passwordHash string) (domain.User, error) {
	f.calls++
	f.email, f.passwordHash = email, passwordHash
	if f.err != nil {
		return domain.User{}, f.err
	}
	return domain.User{ID: uuid.New(), Email: email, PasswordHash: passwordHash, Role: domain.RoleAdmin, IsActive: true}, nil
}

func (f *fakeUserRepository) GetUserByEmail(_ context.Context, email string) (domain.User, error) {
	f.calls++
	f.email = email
	if f.err != nil {
		return domain.User{}, f.err
	}
	if f.existing == nil || f.existing.Email != email {
		return domain.User{}, domain.ErrUserNotFound
	}
	return *f.existing, nil
}

func (f *fakeUserRepository) GetUserByID(_ context.Context, id uuid.UUID) (domain.User, error) {
	f.calls++
	if f.err != nil {
		return domain.User{}, f.err
	}
	if f.existing == nil || f.existing.ID != id {
		return domain.User{}, domain.ErrUserNotFound
	}
	return *f.existing, nil
}

// fakeRefreshTokenRepository mencatat refresh token yang disimpan.
type fakeRefreshTokenRepository struct {
	calls     int
	userID    uuid.UUID
	tokenHash string
	expiresAt time.Time
	err       error
	// oldHash dan owner dipakai RotateRefreshToken: hash token yang ditukar, dan pemilik yang dikembalikan.
	oldHash string
	owner   domain.User
}

func (f *fakeRefreshTokenRepository) CreateRefreshToken(_ context.Context, userID uuid.UUID, tokenHash string, expiresAt time.Time) error {
	f.calls++
	f.userID, f.tokenHash, f.expiresAt = userID, tokenHash, expiresAt
	return f.err
}

func (f *fakeRefreshTokenRepository) RotateRefreshToken(_ context.Context, oldHash, newHash string, newExpiresAt time.Time) (domain.User, error) {
	f.calls++
	f.oldHash, f.tokenHash, f.expiresAt = oldHash, newHash, newExpiresAt
	if f.err != nil {
		return domain.User{}, f.err
	}
	f.userID = f.owner.ID
	return f.owner, nil
}

func (f *fakeRefreshTokenRepository) RevokeRefreshToken(_ context.Context, tokenHash string) error {
	f.calls++
	f.tokenHash = tokenHash
	return f.err
}

// fakeHasher meniru Argon2id tanpa biaya: hash dari "x" adalah "hashed:x".
type fakeHasher struct {
	hashCalls int
	// verified mencatat hash yang diperiksa Verify, untuk membuktikan verifikasi tetap berjalan.
	verified  []string
	verifyErr error
}

func (f *fakeHasher) Hash(password string) string {
	f.hashCalls++
	return "hashed:" + password
}

func (f *fakeHasher) Verify(password, encoded string) (bool, error) {
	f.verified = append(f.verified, encoded)
	if f.verifyErr != nil {
		return false, f.verifyErr
	}
	return encoded == "hashed:"+password, nil
}

// fakeIssuer mengembalikan kredensial tetap dan menghitung berapa kali dipanggil.
type fakeIssuer struct {
	calls int
}

func (f *fakeIssuer) NewMerchantCredentials() domain.MerchantCredentials {
	f.calls++
	return domain.MerchantCredentials{
		APIKey:                 "pws_sk_test",
		APIKeyHash:             "hash-of-pws_sk_test",
		APIKeyPrefix:           "pws_sk_t",
		WebhookSecretEncrypted: "v1:encrypted",
	}
}

// Waktu kedaluwarsa tetap untuk fakeTokenIssuer, supaya hasilnya mudah dibandingkan.
var (
	testAccessExpiry  = time.Date(2026, 11, 15, 10, 15, 0, 0, time.UTC)
	testRefreshExpiry = time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
)

// fakeTokenIssuer mengembalikan token tetap dan mencatat untuk siapa access token dibuat.
type fakeTokenIssuer struct {
	calls     int
	userID    uuid.UUID
	role      domain.Role
	accessErr error
}

func (f *fakeTokenIssuer) NewAccessToken(userID uuid.UUID, role domain.Role) (token.AccessToken, error) {
	f.calls++
	f.userID, f.role = userID, role
	if f.accessErr != nil {
		return token.AccessToken{}, f.accessErr
	}
	return token.AccessToken{Token: "access-token", ExpiresAt: testAccessExpiry}, nil
}

func (f *fakeTokenIssuer) NewRefreshToken() token.RefreshToken {
	f.calls++
	return token.RefreshToken{Token: "pws_rt_test", Hash: "hash-of-pws_rt_test", ExpiresAt: testRefreshExpiry}
}

// testDeps mengumpulkan semua fake, supaya tiap test cukup mengubah fake yang ia butuhkan.
type testDeps struct {
	users         *fakeUserRepository
	refreshTokens *fakeRefreshTokenRepository
	hasher        *fakeHasher
	issuer        *fakeIssuer
	tokens        *fakeTokenIssuer
}

func newTestDeps() *testDeps {
	return &testDeps{
		users:         &fakeUserRepository{},
		refreshTokens: &fakeRefreshTokenRepository{},
		hasher:        &fakeHasher{},
		issuer:        &fakeIssuer{},
		tokens:        &fakeTokenIssuer{},
	}
}

// service membuat Service dari fake. hashCalls di-reset karena NewService sudah meng-hash
// dummy password sekali, jadi test hanya menghitung hash dari method yang diuji.
func (d *testDeps) service() *Service {
	s := NewService(d.users, d.refreshTokens, d.hasher, d.issuer, d.tokens)
	d.hasher.hashCalls = 0
	return s
}

func TestRegister_StoresNormalizedEmailAndHashedPassword(t *testing.T) {
	deps := newTestDeps()
	service := deps.service()

	user, err := service.Register(context.Background(), "  Juna@Example.COM ", "rahasia123")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	if deps.users.email != "juna@example.com" {
		t.Errorf("stored email = %q, want normalized %q", deps.users.email, "juna@example.com")
	}
	if deps.users.passwordHash != "hashed:rahasia123" {
		t.Errorf("stored password = %q, want the hashed value", deps.users.passwordHash)
	}
	if user.Role != domain.RoleUser {
		t.Errorf("role = %q, want %q", user.Role, domain.RoleUser)
	}
}

func TestRegister_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name     string
		email    string
		password string
		wantErr  error
	}{
		{name: "empty email", email: "", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email without at sign", email: "juna.example.com", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email without domain", email: "juna@", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email with display name", email: "Juna <juna@example.com>", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email with inner space", email: "ju na@example.com", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "email too long", email: strings.Repeat("a", 243) + "@example.com", password: "rahasia123", wantErr: ErrInvalidEmail},
		{name: "empty password", email: "juna@example.com", password: "", wantErr: ErrInvalidPassword},
		{name: "password too short", email: "juna@example.com", password: "rahas12", wantErr: ErrInvalidPassword},
		{name: "password too long", email: "juna@example.com", password: strings.Repeat("a1", 64) + "x", wantErr: ErrInvalidPassword},
		{name: "password without digit", email: "juna@example.com", password: "rahasiaku", wantErr: ErrInvalidPassword},
		{name: "password without letter", email: "juna@example.com", password: "12345678", wantErr: ErrInvalidPassword},
		{name: "password of only symbols and digits", email: "juna@example.com", password: "!@#$1234", wantErr: ErrInvalidPassword},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := newTestDeps()
			service := deps.service()

			_, err := service.Register(context.Background(), tt.email, tt.password)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if deps.users.calls != 0 {
				t.Error("repository was called for invalid input")
			}
			if deps.hasher.hashCalls != 0 {
				t.Error("password was hashed for invalid input")
			}
		})
	}
}

func TestRegister_AcceptsBoundaryPasswords(t *testing.T) {
	tests := []struct {
		name     string
		password string
	}{
		{name: "exactly 8 characters", password: "rahasi12"},
		{name: "exactly 128 characters", password: strings.Repeat("a1", 64)},
		// Panjang dihitung per karakter, bukan byte: 128 karakter ini berukuran 192 byte.
		{name: "128 characters with multi-byte letters", password: strings.Repeat("é1", 64)},
		{name: "spaces allowed", password: "kata sandi 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := newTestDeps().service()
			if _, err := service.Register(context.Background(), "juna@example.com", tt.password); err != nil {
				t.Errorf("Register: %v", err)
			}
		})
	}
}

func TestRegister_ReturnsRepositoryError(t *testing.T) {
	deps := newTestDeps()
	deps.users.err = domain.ErrEmailAlreadyExists
	service := deps.service()

	_, err := service.Register(context.Background(), "juna@example.com", "rahasia123")
	if !errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("err = %v, want ErrEmailAlreadyExists", err)
	}
}

func TestRegisterMerchant_StoresMerchantWithCredentials(t *testing.T) {
	deps := newTestDeps()
	service := deps.service()

	got, err := service.RegisterMerchant(context.Background(), "  Kopi@Example.COM ", "rahasia123", "  Toko Kopi  ")
	if err != nil {
		t.Fatalf("RegisterMerchant: %v", err)
	}

	if deps.users.email != "kopi@example.com" {
		t.Errorf("stored email = %q, want normalized %q", deps.users.email, "kopi@example.com")
	}
	if deps.users.passwordHash != "hashed:rahasia123" {
		t.Errorf("stored password = %q, want the hashed value", deps.users.passwordHash)
	}
	want := domain.Merchant{
		BusinessName:           "Toko Kopi",
		APIKeyHash:             "hash-of-pws_sk_test",
		APIKeyPrefix:           "pws_sk_t",
		WebhookSecretEncrypted: "v1:encrypted",
	}
	if deps.users.merchant != want {
		t.Errorf("stored merchant = %+v, want %+v", deps.users.merchant, want)
	}
	if got.APIKey != "pws_sk_test" {
		t.Errorf("APIKey = %q, want the plaintext key from the issuer", got.APIKey)
	}
	if got.User.Role != domain.RoleMerchant || got.Merchant.UserID != got.User.ID {
		t.Errorf("got user %+v and merchant %+v, want a linked merchant account", got.User, got.Merchant)
	}
	if deps.issuer.calls != 1 {
		t.Errorf("issuer called %d times, want 1", deps.issuer.calls)
	}
}

func TestRegisterMerchant_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name         string
		email        string
		password     string
		businessName string
		wantErr      error
	}{
		{name: "invalid email", email: "kopi.example.com", password: "rahasia123", businessName: "Toko Kopi", wantErr: ErrInvalidEmail},
		{name: "weak password", email: "kopi@example.com", password: "rahasiaku", businessName: "Toko Kopi", wantErr: ErrInvalidPassword},
		{name: "empty business name", email: "kopi@example.com", password: "rahasia123", businessName: "", wantErr: ErrInvalidBusinessName},
		{name: "only spaces", email: "kopi@example.com", password: "rahasia123", businessName: "    ", wantErr: ErrInvalidBusinessName},
		{name: "one character after trim", email: "kopi@example.com", password: "rahasia123", businessName: " K ", wantErr: ErrInvalidBusinessName},
		{name: "too long", email: "kopi@example.com", password: "rahasia123", businessName: strings.Repeat("k", 101), wantErr: ErrInvalidBusinessName},
		{name: "newline inside", email: "kopi@example.com", password: "rahasia123", businessName: "Toko\nKopi", wantErr: ErrInvalidBusinessName},
		{name: "tab inside", email: "kopi@example.com", password: "rahasia123", businessName: "Toko\tKopi", wantErr: ErrInvalidBusinessName},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := newTestDeps()
			service := deps.service()

			_, err := service.RegisterMerchant(context.Background(), tt.email, tt.password, tt.businessName)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if deps.users.calls != 0 || deps.issuer.calls != 0 || deps.hasher.hashCalls != 0 {
				t.Errorf("work done for invalid input: repository %d, issuer %d, hash %d",
					deps.users.calls, deps.issuer.calls, deps.hasher.hashCalls)
			}
		})
	}
}

func TestRegisterMerchant_AcceptsBoundaryBusinessNames(t *testing.T) {
	tests := []struct {
		name         string
		businessName string
	}{
		{name: "exactly 2 characters", businessName: "PT"},
		// Panjang dihitung per karakter: 100 karakter ini berukuran 200 byte.
		{name: "100 multi-byte characters", businessName: strings.Repeat("é", 100)},
		{name: "spaces and symbols inside", businessName: "Kopi & Roti No. 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := newTestDeps().service()
			if _, err := service.RegisterMerchant(context.Background(), "kopi@example.com", "rahasia123", tt.businessName); err != nil {
				t.Errorf("RegisterMerchant: %v", err)
			}
		})
	}
}

func TestRegisterMerchant_ReturnsRepositoryError(t *testing.T) {
	deps := newTestDeps()
	deps.users.err = domain.ErrEmailAlreadyExists
	service := deps.service()

	got, err := service.RegisterMerchant(context.Background(), "kopi@example.com", "rahasia123", "Toko Kopi")
	if !errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("err = %v, want ErrEmailAlreadyExists", err)
	}
	if got.APIKey != "" {
		t.Error("API key returned although registration failed")
	}
}
