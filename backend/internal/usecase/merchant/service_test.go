package merchant

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// fakeMerchants mencatat permintaan UpdateMerchantAPIKey; updated false berarti tidak dipanggil.
type fakeMerchants struct {
	err error

	updated bool
	userID  uuid.UUID
	hash    string
	prefix  string
}

func (f *fakeMerchants) GetMerchantByAPIKeyHash(context.Context, string) (domain.Merchant, error) {
	return domain.Merchant{}, errors.New("not used by the merchant usecase")
}

func (f *fakeMerchants) GetMerchantByUserID(context.Context, uuid.UUID) (domain.Merchant, error) {
	return domain.Merchant{}, errors.New("not used by the merchant usecase")
}

func (f *fakeMerchants) UpdateMerchantAPIKey(_ context.Context, userID uuid.UUID, hash, prefix string) error {
	f.updated, f.userID, f.hash, f.prefix = true, userID, hash, prefix
	return f.err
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

	got, err := NewService(merchants, keys).RotateAPIKey(t.Context(), userID)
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
			got, err := NewService(&fakeMerchants{err: repoErr}, &fakeKeys{}).RotateAPIKey(t.Context(), uuid.New())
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
