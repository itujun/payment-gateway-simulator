// Package webhookevent menyusun isi webhook PayWaySim ke merchant. Bentuk JSON di sini adalah
// kontrak dengan server merchant, sama seperti response API, jadi tag JSON ada di package ini,
// bukan di entitas domain.
//
// Kolom webhook_logs.payload hanya menyimpan bagian data event. Amplop yang memuat ID event,
// jenis, dan waktunya disusun saat dikirim (Envelope) dari kolom baris yang sama.
package webhookevent

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Header yang dikirim bersama setiap webhook, selain tanda tangan (webhooksig.Header).
const (
	// HeaderEventID sama dengan field "id" amplop. Pengiriman at-least-once, jadi merchant
	// membuang kiriman ganda dengan mencatat ID ini.
	HeaderEventID = "PayWaySim-Event-Id"
	// HeaderEventType sama dengan field "type" amplop.
	HeaderEventType = "PayWaySim-Event-Type"
)

// currencyIDR adalah satu-satunya mata uang PayWaySim.
const currencyIDR = "IDR"

// envelope adalah body webhook yang diterima merchant.
type envelope struct {
	ID        uuid.UUID               `json:"id"`
	Type      domain.WebhookEventType `json:"type"`
	CreatedAt time.Time               `json:"created_at"`
	Data      json.RawMessage         `json:"data"`
}

// Envelope menyusun body webhook dari kolom baris webhook_logs: ID event, jenis, waktu event
// dibuat (UTC), dan data yang tersimpan. Hasilnya byte yang ditandatangani dan dikirim apa adanya.
// Data yang bukan objek JSON berarti baris rusak, jadi ditolak.
func Envelope(id uuid.UUID, typ domain.WebhookEventType, createdAt time.Time, data []byte) ([]byte, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil || object == nil {
		return nil, errors.New("webhookevent: data must be a JSON object")
	}
	return json.Marshal(envelope{ID: id, Type: typ, CreatedAt: createdAt.UTC(), Data: data})
}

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

// refundData adalah data event refund.succeeded dan refund.failed.
type refundData struct {
	RefundID   uuid.UUID           `json:"refund_id"`
	PaymentID  uuid.UUID           `json:"payment_id"`
	MerchantID uuid.UUID           `json:"merchant_id"`
	Amount     string              `json:"amount"`
	Currency   string              `json:"currency"`
	Status     domain.RefundStatus `json:"status"`
	// FailureCode null untuk refund succeeded.
	FailureCode *domain.RefundFailureCode `json:"failure_code"`
	// Reason null bila merchant tidak mengisinya.
	Reason      *string   `json:"reason"`
	ProcessedAt time.Time `json:"processed_at"`
}

// Refund menyusun event untuk refund yang baru tercatat: jenisnya (refund.succeeded atau
// refund.failed, mengikuti status) dan datanya. Status dan kode kegagalan yang tidak berpasangan
// (aturan chk_refunds_failure) berarti bug di pemanggil, jadi ditolak.
func Refund(r domain.Refund) (domain.WebhookEventType, []byte, error) {
	var typ domain.WebhookEventType
	switch {
	case r.Status == domain.RefundSucceeded && r.FailureCode == nil:
		typ = domain.WebhookRefundSucceeded
	case r.Status == domain.RefundFailed && r.FailureCode != nil:
		typ = domain.WebhookRefundFailed
	default:
		return "", nil, errors.New("webhookevent: refund status and failure code do not match")
	}
	data, err := json.Marshal(refundData{
		RefundID:    r.ID,
		PaymentID:   r.PaymentRequestID,
		MerchantID:  r.MerchantID,
		Amount:      r.Amount.String(),
		Currency:    currencyIDR,
		Status:      r.Status,
		FailureCode: r.FailureCode,
		Reason:      r.Reason,
		ProcessedAt: r.CreatedAt.UTC(),
	})
	if err != nil {
		return "", nil, err
	}
	return typ, data, nil
}
