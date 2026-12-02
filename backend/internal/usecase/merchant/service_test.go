package merchant

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
)

// fakeMerchants mengembalikan merchant dan err untuk setiap method, dan mencatat argumennya.
// updated false berarti UpdateMerchantAPIKey tidak dipanggil; callbackURL nil berarti
// UpdateMerchantCallbackURL tidak dipanggil.
type fakeMerchants struct {
	merchant domain.Merchant
	err      error

	updated bool
	userID  uuid.UUID
	hash    string
	prefix  string

	callbackURL *string
}

func (f *fakeMerchants) GetMerchantByAPIKeyHash(context.Context, string) (domain.Merchant, error) {
	return domain.Merchant{}, errors.New("not used by the merchant usecase")
}

func (f *fakeMerchants) GetMerchantByUserID(_ context.Context, userID uuid.UUID) (domain.Merchant, error) {
	f.userID = userID
	return f.merchant, f.err
}

func (f *fakeMerchants) UpdateMerchantAPIKey(_ context.Context, userID uuid.UUID, hash, prefix string) error {
	f.updated, f.userID, f.hash, f.prefix = true, userID, hash, prefix
	return f.err
}

func (f *fakeMerchants) UpdateMerchantCallbackURL(_ context.Context, userID uuid.UUID, url string) (domain.Merchant, error) {
	f.userID, f.callbackURL = userID, &url
	return f.merchant, f.err
}

// fakeKeys membuat key berbeda di setiap panggilan, seperti mesin aslinya. Key yang sama terus
// akan meloloskan bug "yang disimpan bukan key yang dikembalikan".
type fakeKeys struct {
	issued int
}

func (f *fakeKeys) NewAPIKey() domain.APIKey {
	f.issued++
	n := strconv.Itoa(f.issued)
	return domain.APIKey{Plaintext: "pws_sk_key-" + n, Hash: "hash-of-key-" + n, Prefix: "pws_sk_key-" + n}
}

func TestRotateAPIKey(t *testing.T) {
	merchants := &fakeMerchants{}
	keys := &fakeKeys{}
	userID := uuid.New()

	got, err := NewService(merchants, keys, Config{}).RotateAPIKey(t.Context(), userID)
	if err != nil {
		t.Fatalf("RotateAPIKey: %v", err)
	}
	if keys.issued != 1 {
		t.Errorf("NewAPIKey called %d times, want 1", keys.issued)
	}
	// Database hanya menerima hash dan prefix milik key yang dikembalikan, tidak pernah plaintext-nya.
	if !merchants.updated || merchants.userID != userID || merchants.hash != got.Hash || merchants.prefix != got.Prefix {
		t.Errorf("update = %+v, want user %s with hash %q and prefix %q of the returned key", merchants, userID, got.Hash, got.Prefix)
	}
	if got.Plaintext == "" || merchants.hash == got.Plaintext {
		t.Errorf("key = %+v, stored hash %q: want a plaintext key that is not stored", got, merchants.hash)
	}
}

func TestRotateAPIKey_RepositoryErrors(t *testing.T) {
	for _, repoErr := range []error{domain.ErrMerchantNotFound, domain.ErrUserInactive, errors.New("connection refused")} {
		t.Run(repoErr.Error(), func(t *testing.T) {
			got, err := NewService(&fakeMerchants{err: repoErr}, &fakeKeys{}, Config{}).RotateAPIKey(t.Context(), uuid.New())
			if !errors.Is(err, repoErr) {
				t.Errorf("err = %v, want %v", err, repoErr)
			}
			// Key yang tidak tersimpan tidak boleh sampai ke merchant: key itu tidak akan pernah diterima.
			if got != (domain.APIKey{}) {
				t.Errorf("key = %+v, want zero value", got)
			}
		})
	}
}

func TestProfile(t *testing.T) {
	callback := "https://toko.example/webhook"
	want := domain.Merchant{ID: uuid.New(), BusinessName: "TokoKopi", APIKeyPrefix: "pws_sk_AbCd", CallbackURL: &callback, Balance: 2_500_050}
	merchants := &fakeMerchants{merchant: want}
	userID := uuid.New()

	got, err := NewService(merchants, &fakeKeys{}, Config{}).Profile(t.Context(), userID)
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if got.ID != want.ID || got.Balance != want.Balance || got.CallbackURL != want.CallbackURL || merchants.userID != userID {
		t.Errorf("profile = %+v for user %s, want %+v for user %s", got, merchants.userID, want, userID)
	}
}

// Error repository diteruskan apa adanya: handler membedakan akun hilang (401), nonaktif (403), dan
// error lain (500).
func TestProfile_RepositoryErrors(t *testing.T) {
	for _, repoErr := range []error{domain.ErrMerchantNotFound, domain.ErrUserInactive, errors.New("connection refused")} {
		t.Run(repoErr.Error(), func(t *testing.T) {
			_, err := NewService(&fakeMerchants{err: repoErr}, &fakeKeys{}, Config{}).Profile(t.Context(), uuid.New())
			if !errors.Is(err, repoErr) {
				t.Errorf("err = %v, want %v", err, repoErr)
			}
		})
	}
}

func TestUpdateCallbackURL(t *testing.T) {
	stored := "https://toko.example/webhook"
	updated := domain.Merchant{ID: uuid.New(), CallbackURL: &stored}
	merchants := &fakeMerchants{merchant: updated}
	userID := uuid.New()

	got, err := NewService(merchants, &fakeKeys{}, Config{Callback: callbackurl.Policy{RequireHTTPS: true}}).
		UpdateCallbackURL(t.Context(), userID, "  https://toko.example/webhook \n")
	if err != nil {
		t.Fatalf("UpdateCallbackURL: %v", err)
	}
	// Yang disimpan sudah di-trim; yang dikembalikan adalah profil dari repository.
	if merchants.callbackURL == nil || *merchants.callbackURL != stored || merchants.userID != userID {
		t.Errorf("stored callback %v for user %s, want %q for user %s", merchants.callbackURL, merchants.userID, stored, userID)
	}
	if got.ID != updated.ID {
		t.Errorf("profile = %+v, want the repository result %+v", got, updated)
	}
}

// URL yang pasti ditolak berhenti sebelum database disentuh, dengan aturan yang sama dengan
// override callback di create payment.
func TestUpdateCallbackURL_Invalid(t *testing.T) {
	production := callbackurl.Policy{RequireHTTPS: true}
	tests := []struct {
		name   string
		raw    string
		policy callbackurl.Policy
		want   error
	}{
		{"empty", "", production, ErrCallbackURLEmpty},
		{"spaces only", " \t ", production, ErrCallbackURLEmpty},
		{"relative", "/webhook", production, callbackurl.ErrInvalid},
		{"other scheme", "ftp://toko.example/webhook", production, callbackurl.ErrInvalid},
		{"with credentials", "https://user:pass@toko.example/webhook", production, callbackurl.ErrInvalid},
		{"too long", "https://toko.example/" + strings.Repeat("a", callbackurl.MaxLength), production, callbackurl.ErrInvalid},
		{"http in production", "http://toko.example/webhook", production, callbackurl.ErrHTTPSRequired},
		{"localhost", "https://localhost/webhook", production, callbackurl.ErrPrivateTarget},
		{"private IP", "https://10.0.0.5/webhook", callbackurl.Policy{}, callbackurl.ErrPrivateTarget},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merchants := &fakeMerchants{}
			_, err := NewService(merchants, &fakeKeys{}, Config{Callback: tt.policy}).UpdateCallbackURL(t.Context(), uuid.New(), tt.raw)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if merchants.callbackURL != nil {
				t.Errorf("repository called with %q, want no call", *merchants.callbackURL)
			}
		})
	}
}

// Development: http dan target lokal diterima bila Policy mengizinkannya.
func TestUpdateCallbackURL_DevelopmentPolicy(t *testing.T) {
	merchants := &fakeMerchants{}
	svc := NewService(merchants, &fakeKeys{}, Config{Callback: callbackurl.Policy{AllowPrivate: true}})
	if _, err := svc.UpdateCallbackURL(t.Context(), uuid.New(), "http://localhost:9000/webhook"); err != nil {
		t.Fatalf("UpdateCallbackURL: %v", err)
	}
	if merchants.callbackURL == nil || *merchants.callbackURL != "http://localhost:9000/webhook" {
		t.Errorf("stored callback = %v, want the local URL", merchants.callbackURL)
	}
}

func TestUpdateCallbackURL_RepositoryErrors(t *testing.T) {
	for _, repoErr := range []error{domain.ErrMerchantNotFound, domain.ErrUserInactive, errors.New("connection refused")} {
		t.Run(repoErr.Error(), func(t *testing.T) {
			svc := NewService(&fakeMerchants{err: repoErr}, &fakeKeys{}, Config{})
			if _, err := svc.UpdateCallbackURL(t.Context(), uuid.New(), "https://toko.example/webhook"); !errors.Is(err, repoErr) {
				t.Errorf("err = %v, want %v", err, repoErr)
			}
		})
	}
}
