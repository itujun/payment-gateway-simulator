// Package webhookevent menyusun isi webhook PayWaySim ke merchant. Bentuk JSON di sini adalah
// kontrak dengan server merchant, sama seperti response API, jadi tag JSON ada di package ini,
// bukan di entitas domain.
//
// Kolom webhook_logs.payload hanya menyimpan bagian data event. Amplop yang memuat ID event,
// jenis, dan waktunya disusun saat dikirim (T2.7c) dari kolom baris yang sama.
package webhookevent

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// currencyIDR adalah satu-satunya mata uang PayWaySim.
const currencyIDR = "IDR"

// paymentData adalah data event payment.succeeded.
type paymentData struct {
	PaymentID  uuid.UUID                   `json:"payment_id"`
	MerchantID uuid.UUID                   `json:"merchant_id"`
	Amount     string                      `json:"amount"`
	Currency   string                      `json:"currency"`
	Status     domain.PaymentRequestStatus `json:"status"`
	// Description null bila merchant tidak mengisinya saat membuat invoice.
	Description *string   `json:"description"`
	PaidAt      time.Time `json:"paid_at"`
}

// PaymentSucceeded menyusun data event payment.succeeded dari invoice yang baru dibayar.
// Nominal ditulis sebagai teks ("10000.00"), bukan angka JSON, supaya tidak dibaca sebagai float.
func PaymentSucceeded(p domain.PaymentRequest) ([]byte, error) {
	if p.Status != domain.PaymentRequestPaid || p.PaidAt == nil {
		return nil, errors.New("webhookevent: payment.succeeded needs a paid payment request")
	}
	return json.Marshal(paymentData{
		PaymentID:   p.ID,
		MerchantID:  p.MerchantID,
		Amount:      p.Amount.String(),
		Currency:    currencyIDR,
		Status:      p.Status,
		Description: p.Description,
		PaidAt:      p.PaidAt.UTC(),
	})
}
