// Package merchant berisi logika bisnis dashboard merchant: pengaturan akun dan kredensial.
package merchant

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
)

// ErrCallbackURLEmpty berarti callback default diubah menjadi teks kosong. Callback default tidak
// bisa dihapus lewat dashboard: tanpa callback, invoice baru wajib membawa callback_url sendiri.
var ErrCallbackURLEmpty = errors.New("merchant: callback url empty")

// Credentials membuat API key baru dan membuka webhook secret tersimpan. Di production diisi
// *credential.Issuer, mesin yang sama dengan saat register.
type Credentials interface {
	NewAPIKey() domain.APIKey
	DecryptWebhookSecret(encrypted string) (string, error)
}

// Config adalah pengaturan Service yang berbeda per lingkungan.
type Config struct {
	// Callback adalah aturan callback_url, wajib sama dengan payment.Config.Callback: callback
	// default dan override per invoice sama-sama menjadi tujuan webhook.
	Callback callbackurl.Policy
}

// Service menjalankan alur dashboard merchant.
type Service struct {
	merchants domain.MerchantRepository
	creds     Credentials
	cfg       Config
}

// NewService membuat Service. Di production, merchants diisi *postgres.MerchantRepository.
func NewService(merchants domain.MerchantRepository, creds Credentials, cfg Config) *Service {
	return &Service{merchants: merchants, creds: creds, cfg: cfg}
}

// Profile membaca profil merchant milik userID untuk dashboard: saldo, callback default, dan prefix
// API key. userID selalu dari access token. Error dari repository diteruskan apa adanya:
// domain.ErrMerchantNotFound bila akun bukan merchant, domain.ErrUserInactive bila akunnya nonaktif.
func (s *Service) Profile(ctx context.Context, userID uuid.UUID) (domain.Merchant, error) {
	return s.merchants.GetMerchantByUserID(ctx, userID)
}

// UpdateCallbackURL mengganti callback default merchant milik userID dan mengembalikan profil
// setelah diubah. Aturannya sama dengan override callback saat create payment (callbackurl.Validate
// dengan cfg.Callback), dan URL yang pasti ditolak berhenti sebelum database disentuh. Callback baru
// hanya berlaku untuk invoice berikutnya; invoice yang sudah ada menyimpan callback-nya sendiri.
// Error:
//   - ErrCallbackURLEmpty: raw kosong atau hanya spasi.
//   - callbackurl.ErrInvalid, callbackurl.ErrHTTPSRequired, callbackurl.ErrPrivateTarget.
//   - error dari repository diteruskan apa adanya (ErrMerchantNotFound, ErrUserInactive).
func (s *Service) UpdateCallbackURL(ctx context.Context, userID uuid.UUID, raw string) (domain.Merchant, error) {
	url := strings.TrimSpace(raw)
	if url == "" {
		return domain.Merchant{}, ErrCallbackURLEmpty
	}
	if err := callbackurl.Validate(url, s.cfg.Callback); err != nil {
		return domain.Merchant{}, err
	}
	return s.merchants.UpdateMerchantCallbackURL(ctx, userID, url)
}

// RotateAPIKey mengganti API key merchant milik userID dan mengembalikan key baru. Plaintext-nya
// hanya ada di nilai kembalian ini; database hanya menyimpan hash dan prefix. Key lama langsung
// ditolak Payment API, jadi ini juga jalan keluar bila key hilang atau bocor.
// userID selalu dari access token, jadi merchant hanya bisa merotasi key-nya sendiri.
// Error dari repository diteruskan apa adanya: domain.ErrMerchantNotFound bila akun bukan merchant,
// dan domain.ErrUserInactive bila akunnya nonaktif.
func (s *Service) RotateAPIKey(ctx context.Context, userID uuid.UUID) (domain.APIKey, error) {
	key := s.creds.NewAPIKey()
	if err := s.merchants.UpdateMerchantAPIKey(ctx, userID, key.Hash, key.Prefix); err != nil {
		return domain.APIKey{}, err
	}
	return key, nil
}

// WebhookSecret membuka webhook secret merchant milik userID, supaya server merchant bisa memeriksa
// tanda tangan PayWaySim-Signature. Berbeda dengan API key, secret disimpan terenkripsi (bukan
// hash), jadi bisa ditampilkan lagi kapan saja. userID selalu dari access token.
// Error dari repository diteruskan apa adanya (ErrMerchantNotFound, ErrUserInactive). Secret yang
// gagal dibuka berarti data rusak atau kunci enkripsi salah, jadi error biasa (500).
func (s *Service) WebhookSecret(ctx context.Context, userID uuid.UUID) (string, error) {
	m, err := s.merchants.GetMerchantByUserID(ctx, userID)
	if err != nil {
		return "", err
	}
	secret, err := s.creds.DecryptWebhookSecret(m.WebhookSecretEncrypted)
	if err != nil {
		return "", fmt.Errorf("merchant %s webhook secret: %w", m.ID, err)
	}
	return secret, nil
}
