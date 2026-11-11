package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// fakeUserRepository mencatat argumen yang diterima dan mengembalikan err yang disiapkan.
type fakeUserRepository struct {
	calls        int
	email        string
	passwordHash string
	merchant     domain.Merchant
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

func fakeHash(password string) string { return "hashed:" + password }

func TestRegister_StoresNormalizedEmailAndHashedPassword(t *testing.T) {
	repo := &fakeUserRepository{}
	service := NewService(repo, fakeHash, &fakeIssuer{})

	user, err := service.Register(context.Background(), "  Juna@Example.COM ", "rahasia123")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	if repo.email != "juna@example.com" {
		t.Errorf("stored email = %q, want normalized %q", repo.email, "juna@example.com")
	}
	if repo.passwordHash != "hashed:rahasia123" {
		t.Errorf("stored password = %q, want the hashed value", repo.passwordHash)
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
			repo := &fakeUserRepository{}
			hashed := false
			service := NewService(repo, func(p string) string { hashed = true; return p }, &fakeIssuer{})

			_, err := service.Register(context.Background(), tt.email, tt.password)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if repo.calls != 0 {
				t.Error("repository was called for invalid input")
			}
			if hashed {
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
			service := NewService(&fakeUserRepository{}, fakeHash, &fakeIssuer{})
			if _, err := service.Register(context.Background(), "juna@example.com", tt.password); err != nil {
				t.Errorf("Register: %v", err)
			}
		})
	}
}

func TestRegister_ReturnsRepositoryError(t *testing.T) {
	service := NewService(&fakeUserRepository{err: domain.ErrEmailAlreadyExists}, fakeHash, &fakeIssuer{})

	_, err := service.Register(context.Background(), "juna@example.com", "rahasia123")
	if !errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("err = %v, want ErrEmailAlreadyExists", err)
	}
}

func TestRegisterMerchant_StoresMerchantWithCredentials(t *testing.T) {
	repo := &fakeUserRepository{}
	issuer := &fakeIssuer{}
	service := NewService(repo, fakeHash, issuer)

	got, err := service.RegisterMerchant(context.Background(), "  Kopi@Example.COM ", "rahasia123", "  Toko Kopi  ")
	if err != nil {
		t.Fatalf("RegisterMerchant: %v", err)
	}

	if repo.email != "kopi@example.com" {
		t.Errorf("stored email = %q, want normalized %q", repo.email, "kopi@example.com")
	}
	if repo.passwordHash != "hashed:rahasia123" {
		t.Errorf("stored password = %q, want the hashed value", repo.passwordHash)
	}
	want := domain.Merchant{
		BusinessName:           "Toko Kopi",
		APIKeyHash:             "hash-of-pws_sk_test",
		APIKeyPrefix:           "pws_sk_t",
		WebhookSecretEncrypted: "v1:encrypted",
	}
	if repo.merchant != want {
		t.Errorf("stored merchant = %+v, want %+v", repo.merchant, want)
	}
	if got.APIKey != "pws_sk_test" {
		t.Errorf("APIKey = %q, want the plaintext key from the issuer", got.APIKey)
	}
	if got.User.Role != domain.RoleMerchant || got.Merchant.UserID != got.User.ID {
		t.Errorf("got user %+v and merchant %+v, want a linked merchant account", got.User, got.Merchant)
	}
	if issuer.calls != 1 {
		t.Errorf("issuer called %d times, want 1", issuer.calls)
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
			repo := &fakeUserRepository{}
			issuer := &fakeIssuer{}
			hashed := false
			service := NewService(repo, func(p string) string { hashed = true; return p }, issuer)

			_, err := service.RegisterMerchant(context.Background(), tt.email, tt.password, tt.businessName)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if repo.calls != 0 || issuer.calls != 0 || hashed {
				t.Errorf("work done for invalid input: repository %d, issuer %d, hashed %v", repo.calls, issuer.calls, hashed)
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
			service := NewService(&fakeUserRepository{}, fakeHash, &fakeIssuer{})
			if _, err := service.RegisterMerchant(context.Background(), "kopi@example.com", "rahasia123", tt.businessName); err != nil {
				t.Errorf("RegisterMerchant: %v", err)
			}
		})
	}
}

func TestRegisterMerchant_ReturnsRepositoryError(t *testing.T) {
	service := NewService(&fakeUserRepository{err: domain.ErrEmailAlreadyExists}, fakeHash, &fakeIssuer{})

	got, err := service.RegisterMerchant(context.Background(), "kopi@example.com", "rahasia123", "Toko Kopi")
	if !errors.Is(err, domain.ErrEmailAlreadyExists) {
		t.Errorf("err = %v, want ErrEmailAlreadyExists", err)
	}
	if got.APIKey != "" {
		t.Error("API key returned although registration failed")
	}
}
