package payment

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
)

// Masa berlaku invoice (PRD Bagian 9 poin 3). Batas ini kebijakan, bukan aturan tabel, jadi bisa
// diubah tanpa migration; database hanya menjaga expires_at > created_at.
const (
	MinExpiresIn     = 5 * 60           // 5 menit, dalam detik
	MaxExpiresIn     = 7 * 24 * 60 * 60 // 7 hari, dalam detik
	DefaultExpiresIn = 24 * 60 * 60     // 24 jam, bila merchant tidak mengisi expires_in
)

// MaxDescriptionLength adalah batas deskripsi dalam karakter, sama dengan CHECK kolom
// payment_requests.description (char_length, bukan byte).
const MaxDescriptionLength = 255

var (
	// ErrInvalidDescription berarti deskripsi lebih dari MaxDescriptionLength karakter.
	ErrInvalidDescription = errors.New("payment: invalid description")
	// ErrInvalidExpiresIn berarti expires_in di luar MinExpiresIn sampai MaxExpiresIn detik.
	ErrInvalidExpiresIn = errors.New("payment: invalid expires_in")
	// ErrCallbackURLRequired berarti request tidak mengisi callback_url dan merchant belum punya
	// callback default. Inputnya sah, tetapi invoice tanpa tujuan webhook tidak boleh dibuat.
	ErrCallbackURLRequired = errors.New("payment: callback url required")
)

// CreateInput adalah permintaan membuat invoice dari handler. Satu bentuk untuk dua pintu (Payment
// API dengan API key dan dashboard dengan JWT). Teks masih mentah dari client; Create yang
// membaca dan merapikannya.
type CreateInput struct {
	// MerchantUserID selalu dari identitas pemanggil (API key atau access token), bukan dari body,
	// jadi merchant hanya bisa membuat invoice untuk tokonya sendiri.
	MerchantUserID uuid.UUID
	// Amount berupa teks, mis. "25000.50", dibaca lewat domain.ParseMoney (tanpa float).
	Amount string
	// Description kosong (atau hanya spasi) berarti tanpa deskripsi.
	Description string
	// CallbackURL kosong berarti memakai callback default merchant.
	CallbackURL string
	// ExpiresIn adalah masa berlaku dalam detik; nil berarti DefaultExpiresIn.
	ExpiresIn *int64
}

// Create membuat invoice pending milik merchant pemanggil. Tidak ada uang yang berpindah, jadi
// cukup membaca merchant lalu satu INSERT, tanpa transaction. Input yang pasti ditolak berhenti
// sebelum database dibaca.
// Error:
//   - domain.ErrInvalidMoney, domain.ErrInvalidAmount: nominal tidak sah atau nol.
//   - ErrInvalidDescription, ErrInvalidExpiresIn: lihat masing-masing.
//   - callbackurl.ErrInvalid, callbackurl.ErrHTTPSRequired, callbackurl.ErrPrivateTarget:
//     callback_url dari request tidak sah.
//   - ErrCallbackURLRequired: tidak ada callback dari request maupun default merchant.
//   - error dari repository diteruskan apa adanya: domain.ErrMerchantNotFound bila akun bukan
//     merchant, dan domain.ErrUserInactive bila akunnya nonaktif. Jalur JWT butuh cek ini, karena
//     access token tetap berlaku sampai 15 menit setelah akun dinonaktifkan.
func (s *Service) Create(ctx context.Context, in CreateInput) (domain.PaymentRequest, error) {
	amount, err := domain.ParseMoney(in.Amount)
	if err != nil {
		return domain.PaymentRequest{}, err
	}
	if amount == 0 {
		return domain.PaymentRequest{}, domain.ErrInvalidAmount
	}
	description, err := parseDescription(in.Description)
	if err != nil {
		return domain.PaymentRequest{}, err
	}
	override := strings.TrimSpace(in.CallbackURL)
	if override != "" {
		if err := callbackurl.Validate(override, s.cfg.Callback); err != nil {
			return domain.PaymentRequest{}, err
		}
	}
	ttl, err := parseExpiresIn(in.ExpiresIn)
	if err != nil {
		return domain.PaymentRequest{}, err
	}

	merchant, err := s.merchants.GetMerchantByUserID(ctx, in.MerchantUserID)
	if err != nil {
		return domain.PaymentRequest{}, err
	}
	callback := override
	if callback == "" && merchant.CallbackURL != nil {
		callback = *merchant.CallbackURL
	}
	if callback == "" {
		return domain.PaymentRequest{}, ErrCallbackURLRequired
	}

	return s.payments.CreatePaymentRequest(ctx, domain.PaymentRequestDraft{
		MerchantID:  merchant.ID,
		Amount:      amount,
		Description: description,
		CallbackURL: callback,
		TTL:         ttl,
	})
}

// parseDescription merapikan deskripsi. Kosong setelah di-trim menjadi nil (disimpan NULL),
// karena kolom description menolak teks kosong.
func parseDescription(raw string) (*string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > MaxDescriptionLength {
		return nil, ErrInvalidDescription
	}
	return &trimmed, nil
}

// parseExpiresIn mengubah expires_in (detik) menjadi durasi. nil berarti DefaultExpiresIn;
// 0 dan nilai negatif ditolak seperti nilai di luar batas lainnya.
func parseExpiresIn(seconds *int64) (time.Duration, error) {
	if seconds == nil {
		return DefaultExpiresIn * time.Second, nil
	}
	if *seconds < MinExpiresIn || *seconds > MaxExpiresIn {
		return 0, ErrInvalidExpiresIn
	}
	return time.Duration(*seconds) * time.Second, nil
}
