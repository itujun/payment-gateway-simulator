package midtrans

import (
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// notification adalah field notifikasi Midtrans yang dibutuhkan untuk verifikasi. Field lain
// (transaction_status, fraud_status, dsb.) sengaja tidak dibaca: signature tidak mencakupnya,
// jadi isinya tidak bisa dipercaya. Semua bertipe string, karena signature dihitung dari teks
// apa adanya: gross_amount "10000.00" dan "10000" menghasilkan signature berbeda (terbukti T1.12).
type notification struct {
	OrderID      string `json:"order_id"`
	StatusCode   string `json:"status_code"`
	GrossAmount  string `json:"gross_amount"`
	SignatureKey string `json:"signature_key"`
}

// VerifyNotification membaca body notifikasi Midtrans dan memeriksa signature-nya:
// SHA512(order_id + status_code + gross_amount + ServerKey) dalam hex huruf kecil.
// Error:
//   - body bukan JSON, atau field di atas tidak ada atau bukan teks: membungkus
//     domain.ErrInvalidNotification.
//   - signature tidak cocok: membungkus domain.ErrInvalidNotificationSignature.
//
// Nilai server key dan signature tidak pernah ikut pesan error.
func (c *Client) VerifyNotification(body []byte) (domain.PaymentNotification, error) {
	// Tanpa key, signature bisa dihitung siapa pun dari isi notifikasi itu sendiri.
	if c.cfg.ServerKey == "" {
		return domain.PaymentNotification{}, errors.New("midtrans: server key is not configured")
	}

	var n notification
	if err := json.Unmarshal(body, &n); err != nil {
		return domain.PaymentNotification{}, fmt.Errorf("midtrans: %w: %w", domain.ErrInvalidNotification, err)
	}
	if missing := n.missingFields(); len(missing) > 0 {
		return domain.PaymentNotification{}, fmt.Errorf("midtrans: %w: missing %s",
			domain.ErrInvalidNotification, strings.Join(missing, ", "))
	}

	want := signature(n.OrderID, n.StatusCode, n.GrossAmount, c.cfg.ServerKey)
	// ConstantTimeCompare: lama perbandingan tidak bergantung pada berapa karakter awal yang
	// cocok, jadi signature tidak bisa ditebak sedikit demi sedikit dari waktu jawab.
	if subtle.ConstantTimeCompare([]byte(n.SignatureKey), []byte(want)) != 1 {
		return domain.PaymentNotification{}, fmt.Errorf("midtrans: %w for order %s",
			domain.ErrInvalidNotificationSignature, n.OrderID)
	}
	return domain.PaymentNotification{OrderID: n.OrderID}, nil
}

// missingFields mengembalikan nama field wajib yang kosong, sesuai urutan di struct.
func (n notification) missingFields() []string {
	var missing []string
	for _, f := range []struct{ name, value string }{
		{"order_id", n.OrderID},
		{"status_code", n.StatusCode},
		{"gross_amount", n.GrossAmount},
		{"signature_key", n.SignatureKey},
	} {
		if f.value == "" {
			missing = append(missing, f.name)
		}
	}
	return missing
}

// signature menghitung signature notifikasi Midtrans dalam hex huruf kecil.
func signature(orderID, statusCode, grossAmount, serverKey string) string {
	sum := sha512.Sum512([]byte(orderID + statusCode + grossAmount + serverKey))
	return hex.EncodeToString(sum[:])
}
