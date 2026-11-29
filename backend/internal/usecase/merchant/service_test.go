package merchant

import (
	"context"
	"errors"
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

func (f *fakeMerchants) UpdateMerchantAPIKey(_ context.Context, userID uuid.UUID, hash, prefix string) error {
	f.updated, f.userID, f.hash, f.prefix = true, userID, hash, prefix
	return f.err
}

// fakeKeys mengembalikan key tetap supaya test bisa membandingkan apa yang disimpan.
type fakeKeys struct{}

var testKey = domain.APIKey{Plaintext: "pws_sk_new-key", Hash: "hash-of-new-key", Prefix: "pws_sk_new"}

func (fakeKeys) NewAPIKey() domain.APIKey { return testKey }

func TestRotateAPIKey(t *testing.T) {
	merchants := &fakeMerchants{}
	userID := uuid.New()

	got, err := NewService(merchants, fakeKeys{}).RotateAPIKey(t.Context(), userID)
	if err != nil {
		t.Fatalf("RotateAPIKey: %v", err)
	}
	if got != testKey {
		t.Errorf("key = %+v, want %+v", got, testKey)
	}
	// Database hanya menerima hash dan prefix milik key yang dikembalikan, tidak pernah plaintext-nya.
	if !merchants.updated || merchants.userID != userID || merchants.hash != testKey.Hash || merchants.prefix != testKey.Prefix {
		t.Errorf("update = %+v, want user %s with hash %q and prefix %q", merchants, userID, testKey.Hash, testKey.Prefix)
	}
}

func TestRotateAPIKey_RepositoryErrors(t *testing.T) {
	for _, repoErr := range []error{domain.ErrMerchantNotFound, domain.ErrUserInactive, errors.New("connection refused")} {
		t.Run(repoErr.Error(), func(t *testing.T) {
			got, err := NewService(&fakeMerchants{err: repoErr}, fakeKeys{}).RotateAPIKey(t.Context(), uuid.New())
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
