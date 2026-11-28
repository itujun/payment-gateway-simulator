package midtrans

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// statusResponse adalah field response status API yang dipakai. Bentuknya sama dengan
// notifikasi, termasuk gross_amount sebagai teks ("50000.00").
type statusResponse struct {
	StatusCode        string `json:"status_code"`
	StatusMessage     string `json:"status_message"`
	OrderID           string `json:"order_id"`
	GrossAmount       string `json:"gross_amount"`
	TransactionStatus string `json:"transaction_status"`
	FraudStatus       string `json:"fraud_status"`
}

// statusNotFound adalah status_code di body untuk order yang tidak dikenal Midtrans. Response-nya
// tetap HTTP 200 (terbukti di Sandbox), jadi kode HTTP saja tidak cukup.
const statusNotFound = "404"

// GetPaymentStatus menanyakan status pembayaran orderID langsung ke Midtrans
// (GET /v2/{order_id}/status). Hasilnya dari server Midtrans sendiri, bukan dari notifikasi yang
// bisa dikirim ulang, jadi inilah yang dipakai untuk mengubah status top-up.
// Error:
//   - order ID kosong: error biasa tanpa memanggil Midtrans (bug pemanggil).
//   - Midtrans tidak mengenal order (mis. halaman Snap belum pernah dipakai memilih metode
//     bayar): membungkus domain.ErrPaymentNotFound.
//   - ctx pemanggil selesai: membungkus ctx.Err().
//   - kegagalan lain dari sisi Midtrans: membungkus domain.ErrPaymentGatewayUnavailable.
func (c *Client) GetPaymentStatus(ctx context.Context, orderID string) (domain.PaymentStatus, error) {
	if orderID == "" {
		return domain.PaymentStatus{}, errors.New("midtrans: empty order ID")
	}
	status, raw, err := c.call(ctx, http.MethodGet, c.apiURL+"/v2/"+url.PathEscape(orderID)+"/status", nil, nil)
	if err != nil {
		return domain.PaymentStatus{}, err
	}
	if status != http.StatusOK {
		return domain.PaymentStatus{}, gatewayError("HTTP %d: %s", status, http.StatusText(status))
	}

	var out statusResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return domain.PaymentStatus{}, gatewayError("HTTP 200 response is not valid JSON: %v", err)
	}
	if out.StatusCode == statusNotFound {
		return domain.PaymentStatus{}, fmt.Errorf("midtrans: %w: order %s", domain.ErrPaymentNotFound, orderID)
	}
	if out.TransactionStatus == "" {
		return domain.PaymentStatus{}, gatewayError("response without transaction_status: status_code %q: %s",
			out.StatusCode, out.StatusMessage)
	}
	// Jawaban untuk order lain tidak boleh dipakai, walau kecil kemungkinannya.
	if out.OrderID != orderID {
		return domain.PaymentStatus{}, gatewayError("response for order %q, want %q", out.OrderID, orderID)
	}
	amount, err := domain.ParseMoney(out.GrossAmount)
	if err != nil {
		return domain.PaymentStatus{}, gatewayError("invalid gross_amount %q", out.GrossAmount)
	}

	return domain.PaymentStatus{
		OrderID:       orderID,
		Amount:        amount,
		Outcome:       paymentOutcome(out.TransactionStatus, out.FraudStatus),
		GatewayStatus: out.TransactionStatus,
	}, nil
}

// paymentOutcome menerjemahkan transaction_status (dan fraud_status untuk kartu) Midtrans.
// status_code tidak dipakai: cancel dan settlement sama-sama "200" (terbukti di Sandbox).
func paymentOutcome(transactionStatus, fraudStatus string) domain.PaymentOutcome {
	switch transactionStatus {
	case "settlement":
		return domain.PaymentPaid
	case "capture":
		// Kartu kredit: capture baru final bila lolos fraud check; "challenge" masih ditinjau.
		if fraudStatus == "accept" {
			return domain.PaymentPaid
		}
		return domain.PaymentPending
	case "pending":
		return domain.PaymentPending
	case "deny", "cancel", "failure":
		return domain.PaymentFailed
	case "expire":
		return domain.PaymentExpired
	default:
		// refund, partial_refund, chargeback, partial_chargeback, authorize, atau status baru.
		return domain.PaymentUnhandled
	}
}
