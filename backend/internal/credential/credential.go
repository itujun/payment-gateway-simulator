// Package credential membuat kredensial merchant: API key dan webhook secret.
package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// KeySize adalah panjang kunci enkripsi AES-256 dalam byte.
const KeySize = 32

const (
	// Awalan khas memudahkan manusia dan secret scanner (mis. GitHub) mengenali key yang bocor.
	// "sk" berarti secret key, mengikuti kebiasaan Stripe.
	apiKeyPrefix        = "pws_sk_"
	webhookSecretPrefix = "whsec_"
	// 32 byte = 256 bit acak: mustahil ditebak, jadi SHA-256 tanpa salt sudah aman untuk API key.
	randomBytes = 32
	// Karakter acak yang ikut ditampilkan di dashboard: cukup untuk membedakan key,
	// terlalu sedikit untuk menebak sisanya.
	displayedRandomChars = 8
	// Versi format ciphertext. Bila master key dirotasi, data lama tetap bisa dikenali.
	encryptedVersion = "v1:"
)

// ErrInvalidEncryptedSecret berarti secret terenkripsi rusak, diubah, atau dibuat dengan kunci lain.
var ErrInvalidEncryptedSecret = errors.New("credential: invalid encrypted secret")

// Issuer membuat kredensial merchant baru dan membuka webhook secret yang tersimpan.
type Issuer struct {
	aead cipher.AEAD
}

// NewIssuer membuat Issuer dengan kunci AES-256 (tepat KeySize byte).
func NewIssuer(key []byte) (*Issuer, error) {
	// aes.NewCipher juga menerima 16 dan 24 byte (AES-128/192), jadi panjang dicek sendiri.
	if len(key) != KeySize {
		return nil, fmt.Errorf("credential: encryption key must be %d bytes, got %d", KeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("credential: create cipher: %w", err)
	}
	// Sejak Go 1.24: Seal membuat nonce acak sendiri dan menempelkannya di depan ciphertext,
	// jadi nonce tidak mungkin terpakai dua kali karena lupa dibuat.
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("credential: create gcm: %w", err)
	}
	return &Issuer{aead: aead}, nil
}

// NewMerchantCredentials membuat API key dan webhook secret baru, untuk merchant yang baru mendaftar.
func (i *Issuer) NewMerchantCredentials() domain.MerchantCredentials {
	apiKey := i.NewAPIKey()
	return domain.MerchantCredentials{
		APIKey:                 apiKey.Plaintext,
		APIKeyHash:             apiKey.Hash,
		APIKeyPrefix:           apiKey.Prefix,
		WebhookSecretEncrypted: i.encrypt(webhookSecretPrefix + randomToken()),
	}
}

// NewAPIKey membuat API key baru saja, untuk rotasi. Method milik Issuer (walau tidak memakai
// kunci enkripsi) supaya usecase cukup bergantung pada satu pembuat kredensial.
func (*Issuer) NewAPIKey() domain.APIKey {
	plaintext := apiKeyPrefix + randomToken()
	return domain.APIKey{
		Plaintext: plaintext,
		Hash:      HashAPIKey(plaintext),
		Prefix:    plaintext[:len(apiKeyPrefix)+displayedRandomChars],
	}
}

// HashAPIKey mengembalikan SHA-256 (hex) dari API key. Hasilnya deterministik,
// jadi bisa dipakai mencari merchant dari key yang dikirim client.
func HashAPIKey(apiKey string) string {
	sum := sha256.Sum256([]byte(apiKey))
	return hex.EncodeToString(sum[:])
}

// HasAPIKeyPrefix melaporkan apakah raw berawalan seperti API key PayWaySim. Token lain, mis.
// access token JWT yang salah alamat, bisa ditolak tanpa bertanya ke database.
func HasAPIKeyPrefix(raw string) bool {
	return strings.HasPrefix(raw, apiKeyPrefix)
}

// DecryptWebhookSecret membuka webhook secret tersimpan, untuk menandatangani webhook ke merchant.
func (i *Issuer) DecryptWebhookSecret(encrypted string) (string, error) {
	encoded, ok := strings.CutPrefix(encrypted, encryptedVersion)
	if !ok {
		return "", ErrInvalidEncryptedSecret
	}
	sealed, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", ErrInvalidEncryptedSecret
	}
	// Open gagal bila satu byte saja diubah: GCM memeriksa tag autentikasi, bukan hanya mendekripsi.
	plaintext, err := i.aead.Open(nil, nil, sealed, nil)
	if err != nil {
		return "", ErrInvalidEncryptedSecret
	}
	return string(plaintext), nil
}

func (i *Issuer) encrypt(plaintext string) string {
	// Nonce nil karena dibuat otomatis oleh NewGCMWithRandomNonce.
	sealed := i.aead.Seal(nil, nil, []byte(plaintext), nil) //nolint:gosec // G407 alarm palsu: nonce acak dibuat NewGCMWithRandomNonce
	return encryptedVersion + base64.StdEncoding.EncodeToString(sealed)
}

// randomToken mengembalikan randomBytes byte acak dalam base64url tanpa padding (aman di header dan URL).
func randomToken() string {
	b := make([]byte, randomBytes)
	// Sejak Go 1.24, crypto/rand.Read tidak pernah mengembalikan error.
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
