package credential

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

// Panjang base64url tanpa padding dari 32 byte acak.
const tokenLength = 43

func newTestIssuer(t *testing.T, fill byte) *Issuer {
	t.Helper()
	issuer, err := NewIssuer(bytes.Repeat([]byte{fill}, KeySize))
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}
	return issuer
}

func TestNewIssuerRejectsWrongKeySize(t *testing.T) {
	// 16 dan 24 byte valid untuk AES-128/192, tapi proyek ini mewajibkan AES-256.
	for _, size := range []int{0, 16, 24, 31, 33} {
		if _, err := NewIssuer(make([]byte, size)); err == nil {
			t.Errorf("NewIssuer with %d-byte key: expected an error, got nil", size)
		}
	}
}

func TestNewMerchantCredentials(t *testing.T) {
	issuer := newTestIssuer(t, 1)

	creds := issuer.NewMerchantCredentials()

	if !strings.HasPrefix(creds.APIKey, apiKeyPrefix) || len(creds.APIKey) != len(apiKeyPrefix)+tokenLength {
		t.Errorf("APIKey = %q, want %q + %d characters", creds.APIKey, apiKeyPrefix, tokenLength)
	}
	if creds.APIKeyHash != HashAPIKey(creds.APIKey) {
		t.Errorf("APIKeyHash = %q, want SHA-256 of APIKey", creds.APIKeyHash)
	}
	if want := creds.APIKey[:len(apiKeyPrefix)+displayedRandomChars]; creds.APIKeyPrefix != want {
		t.Errorf("APIKeyPrefix = %q, want %q", creds.APIKeyPrefix, want)
	}

	secret, err := issuer.DecryptWebhookSecret(creds.WebhookSecretEncrypted)
	if err != nil {
		t.Fatalf("DecryptWebhookSecret: %v", err)
	}
	if !strings.HasPrefix(secret, webhookSecretPrefix) || len(secret) != len(webhookSecretPrefix)+tokenLength {
		t.Errorf("webhook secret = %q, want %q + %d characters", secret, webhookSecretPrefix, tokenLength)
	}
	if strings.Contains(creds.WebhookSecretEncrypted, secret) {
		t.Error("encrypted webhook secret contains the plaintext")
	}
}

func TestNewMerchantCredentialsAreUnique(t *testing.T) {
	issuer := newTestIssuer(t, 1)

	first := issuer.NewMerchantCredentials()
	second := issuer.NewMerchantCredentials()

	if first.APIKey == second.APIKey {
		t.Error("two calls returned the same API key")
	}
	if first.WebhookSecretEncrypted == second.WebhookSecretEncrypted {
		t.Error("two calls returned the same encrypted webhook secret")
	}
}

// Key hasil rotasi wajib berbentuk sama dengan key saat register, supaya APIKeyAuth menerimanya.
func TestNewAPIKey(t *testing.T) {
	issuer := newTestIssuer(t, 1)

	key := issuer.NewAPIKey()

	if !HasAPIKeyPrefix(key.Plaintext) || len(key.Plaintext) != len(apiKeyPrefix)+tokenLength {
		t.Errorf("Plaintext = %q, want %q + %d characters", key.Plaintext, apiKeyPrefix, tokenLength)
	}
	if key.Hash != HashAPIKey(key.Plaintext) {
		t.Errorf("Hash = %q, want SHA-256 of Plaintext", key.Hash)
	}
	if want := key.Plaintext[:len(apiKeyPrefix)+displayedRandomChars]; key.Prefix != want {
		t.Errorf("Prefix = %q, want %q", key.Prefix, want)
	}
	if issuer.NewAPIKey().Plaintext == key.Plaintext {
		t.Error("two calls returned the same API key")
	}
}

func TestEncryptUsesRandomNonce(t *testing.T) {
	issuer := newTestIssuer(t, 1)

	// Plaintext sama harus menghasilkan ciphertext berbeda, karena nonce selalu baru.
	first := issuer.encrypt("whsec_same")
	second := issuer.encrypt("whsec_same")
	if first == second {
		t.Error("encrypting the same plaintext twice returned the same ciphertext")
	}
}

func TestHashAPIKey(t *testing.T) {
	// Vektor uji resmi SHA-256 untuk "abc" (FIPS 180-2).
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got := HashAPIKey("abc"); got != want {
		t.Errorf("HashAPIKey(%q) = %q, want %q", "abc", got, want)
	}
}

func TestHasAPIKeyPrefix(t *testing.T) {
	issuer, err := NewIssuer(make([]byte, KeySize))
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}
	tests := []struct {
		raw  string
		want bool
	}{
		{issuer.NewMerchantCredentials().APIKey, true},
		{"pws_sk_", true},
		{"PWS_SK_abc", false},
		{"pws_rt_abc", false}, // refresh token
		{"eyJhbGciOiJIUzI1NiJ9.e30.sig", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := HasAPIKeyPrefix(tt.raw); got != tt.want {
			t.Errorf("HasAPIKeyPrefix(%q) = %v, want %v", tt.raw, got, tt.want)
		}
	}
}

func TestDecryptWebhookSecretRejectsInvalidInput(t *testing.T) {
	issuer := newTestIssuer(t, 1)
	valid := issuer.encrypt("whsec_test")

	sealed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(valid, encryptedVersion))
	if err != nil {
		t.Fatalf("decode valid ciphertext: %v", err)
	}
	// Ubah satu bit di byte terakhir (bagian tag autentikasi).
	sealed[len(sealed)-1] ^= 1
	tampered := encryptedVersion + base64.StdEncoding.EncodeToString(sealed)

	tests := []struct {
		name      string
		issuer    *Issuer
		encrypted string
	}{
		{name: "wrong key", issuer: newTestIssuer(t, 2), encrypted: valid},
		{name: "tampered", issuer: issuer, encrypted: tampered},
		{name: "missing version", issuer: issuer, encrypted: strings.TrimPrefix(valid, encryptedVersion)},
		{name: "unknown version", issuer: issuer, encrypted: "v2:" + strings.TrimPrefix(valid, encryptedVersion)},
		{name: "not base64", issuer: issuer, encrypted: encryptedVersion + "!!!"},
		{name: "too short", issuer: issuer, encrypted: encryptedVersion + base64.StdEncoding.EncodeToString([]byte("short"))},
		{name: "empty", issuer: issuer, encrypted: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.issuer.DecryptWebhookSecret(tt.encrypted)
			if !errors.Is(err, ErrInvalidEncryptedSecret) {
				t.Errorf("got error %v, want ErrInvalidEncryptedSecret", err)
			}
		})
	}
}
