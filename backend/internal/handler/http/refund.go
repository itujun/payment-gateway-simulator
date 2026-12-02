package httphandler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/refund"
	"go.uber.org/zap"
)

// RefundService adalah method usecase refund yang dipakai handler.
type RefundService interface {
	Create(ctx context.Context, in refund.CreateInput) (domain.Refund, error)
}

// createRefundRequest berisi alasan refund yang opsional; body boleh tidak dikirim sama sekali.
// Invoice dari path dan merchant dari kredensial, jadi keduanya sengaja tidak ada di body.
type createRefundRequest struct {
	Reason string `json:"reason" validate:"optional" maxLength:"255" example:"Barang rusak saat diterima"`
} //	@name	CreateRefundRequest

// refundResponse adalah refund yang tercatat. Isinya sama dengan data webhook refund.succeeded dan
// refund.failed, ditambah reference_id, supaya merchant bisa mencocokkan response dengan event.
type refundResponse struct {
	RefundID   uuid.UUID `json:"refund_id" swaggertype:"string" format:"uuid"`
	PaymentID  uuid.UUID `json:"payment_id" swaggertype:"string" format:"uuid"`
	MerchantID uuid.UUID `json:"merchant_id" swaggertype:"string" format:"uuid"`
	// Amount selalu sama dengan amount invoice: refund selalu penuh.
	Amount   string `json:"amount" example:"25000.50"`
	Currency string `json:"currency" example:"IDR" enums:"IDR"`
	Status   string `json:"status" example:"succeeded" enums:"succeeded,failed"`
	// FailureCode null untuk refund succeeded.
	FailureCode *string `json:"failure_code" extensions:"x-nullable" enums:"insufficient_merchant_balance,wallet_balance_limit"`
	// Reason null bila merchant tidak mengisinya.
	Reason      *string   `json:"reason" extensions:"x-nullable" example:"Barang rusak saat diterima"`
	ReferenceID uuid.UUID `json:"reference_id" swaggertype:"string" format:"uuid"`
	ProcessedAt time.Time `json:"processed_at" format:"date-time"`
} //	@name	Refund

func newRefundResponse(r domain.Refund) refundResponse {
	response := refundResponse{
		RefundID:    r.ID,
		PaymentID:   r.PaymentRequestID,
		MerchantID:  r.MerchantID,
		Amount:      r.Amount.String(),
		Currency:    currencyIDR,
		Status:      string(r.Status),
		Reason:      r.Reason,
		ReferenceID: r.ReferenceID,
		ProcessedAt: r.CreatedAt,
	}
	if r.FailureCode != nil {
		response.FailureCode = new(string(*r.FailureCode))
	}
	return response
}

type refundHandler struct {
	refunds RefundService
}

// create menangani POST /api/v1/payments/:id/refund (Payment API): refund penuh invoice milik
// merchant pemilik API key. Dipanggil server merchant, bukan browser.
//
//	@Summary		Refund a paid payment request (Payment API)
//	@Description	Refunds the full amount of a paid invoice in one database transaction: the merchant's balance is debited and the payer's wallet is credited. The request body is optional.
//	@Description	Every attempted refund returns 201 and is sent as a webhook: status succeeded, or failed with failure_code (insufficient_merchant_balance, wallet_balance_limit) when no money could move. A failed refund keeps the invoice paid, so it can be retried with a new Idempotency-Key.
//	@Description	An invoice of another merchant is answered like one that does not exist (404).
//	@Description	Shares its rate limit and Idempotency-Key records with POST /merchant/payments/{id}/refund.
//	@Tags			payments
//	@Accept			json
//	@Produce		json
//	@Security		APIKeyAuth
//	@Param			id				path		string				true	"Payment request ID"	format(uuid)
//	@Param			Idempotency-Key	header		string				true	"Unique per refund intent, e.g. a UUID; reuse it only to retry the same request"
//	@Param			request			body		createRefundRequest	false	"Optional reason, up to 255 characters"
//	@Success		201				{object}	refundResponse
//	@Header			201				{string}	Idempotent-Replayed	"true when the response is replayed from an earlier request"
//	@Failure		400				{object}	apierror.Response	"INVALID_REQUEST, VALIDATION_ERROR, IDEMPOTENCY_KEY_REQUIRED or INVALID_IDEMPOTENCY_KEY"
//	@Failure		401				{object}	apierror.Response	"UNAUTHORIZED (missing or invalid API key)"
//	@Failure		403				{object}	apierror.Response	"ACCOUNT_DISABLED"
//	@Failure		404				{object}	apierror.Response	"PAYMENT_NOT_FOUND"
//	@Failure		409				{object}	apierror.Response	"PAYMENT_ALREADY_REFUNDED or IDEMPOTENCY_IN_PROGRESS"
//	@Header			409				{integer}	Retry-After			"Seconds to wait before retrying (IDEMPOTENCY_IN_PROGRESS only)"
//	@Failure		413				{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		422				{object}	apierror.Response	"PAYMENT_NOT_REFUNDABLE or IDEMPOTENCY_KEY_REUSED"
//	@Failure		429				{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500				{object}	apierror.Response	"INTERNAL_ERROR"
//	@Failure		503				{object}	apierror.Response	"SERVICE_UNAVAILABLE (idempotency store is down)"
//	@Header			503				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Router			/payments/{id}/refund [post]
func (h *refundHandler) create(c *gin.Context) {
	h.createRefund(c)
}

// createFromDashboard menangani POST /api/v1/merchant/payments/:id/refund: sama dengan create,
// tetapi lewat login dashboard (JWT), karena API key tidak boleh ada di browser.
//
//	@Summary		Refund a paid payment request (dashboard)
//	@Description	Same as POST /payments/{id}/refund, for the merchant dashboard: authenticated with the access token instead of the API key.
//	@Description	Shares its rate limit and Idempotency-Key records with POST /payments/{id}/refund.
//	@Tags			merchant
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id				path		string				true	"Payment request ID"	format(uuid)
//	@Param			Idempotency-Key	header		string				true	"Unique per refund intent, e.g. a UUID; reuse it only to retry the same request"
//	@Param			request			body		createRefundRequest	false	"Optional reason, up to 255 characters"
//	@Success		201				{object}	refundResponse
//	@Header			201				{string}	Idempotent-Replayed	"true when the response is replayed from an earlier request"
//	@Failure		400				{object}	apierror.Response	"INVALID_REQUEST, VALIDATION_ERROR, IDEMPOTENCY_KEY_REQUIRED or INVALID_IDEMPOTENCY_KEY"
//	@Failure		401				{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403				{object}	apierror.Response	"FORBIDDEN (not a merchant account) or ACCOUNT_DISABLED"
//	@Failure		404				{object}	apierror.Response	"PAYMENT_NOT_FOUND"
//	@Failure		409				{object}	apierror.Response	"PAYMENT_ALREADY_REFUNDED or IDEMPOTENCY_IN_PROGRESS"
//	@Header			409				{integer}	Retry-After			"Seconds to wait before retrying (IDEMPOTENCY_IN_PROGRESS only)"
//	@Failure		413				{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		422				{object}	apierror.Response	"PAYMENT_NOT_REFUNDABLE or IDEMPOTENCY_KEY_REUSED"
//	@Failure		429				{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500				{object}	apierror.Response	"INTERNAL_ERROR"
//	@Failure		503				{object}	apierror.Response	"SERVICE_UNAVAILABLE (idempotency store is down)"
//	@Header			503				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Router			/merchant/payments/{id}/refund [post]
func (h *refundHandler) createFromDashboard(c *gin.Context) {
	h.createRefund(c)
}

// createRefund adalah isi bersama kedua pintu. Identitas dari APIKeyAuth atau Auth punya bentuk
// yang sama (token.Claims), jadi handler tidak perlu tahu pintu mana yang dipakai.
func (h *refundHandler) createRefund(c *gin.Context) {
	ctx := c.Request.Context()
	claims, hasClaims := middleware.ClaimsFrom(c)
	referenceID, hasReference := middleware.ReferenceIDFrom(c)
	if !hasClaims || !hasReference {
		// Bug penyusunan route, bukan kesalahan client: penjaga login atau Idempotency belum dipasang.
		logger.FromContext(ctx).Error("create refund used without authentication or Idempotency")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	paymentID, ok := paymentIDParam(c)
	if !ok {
		return
	}
	var req createRefundRequest
	if !bindOptionalJSON(c, &req) {
		return
	}

	result, err := h.refunds.Create(ctx, refund.CreateInput{
		MerchantUserID: claims.UserID,
		PaymentID:      paymentID,
		Reason:         req.Reason,
		ReferenceID:    referenceID,
	})
	if err != nil {
		writeRefundError(c, err)
		return
	}

	// 201 juga untuk refund failed: refund-nya tetap tercatat dan dikirim sebagai webhook. Status
	// 2xx membuat middleware Idempotency menyimpannya, jadi retry dengan key yang sama menerima hasil
	// yang sama, tanpa mencoba lagi.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, newRefundResponse(result))
}

// writeRefundError memetakan error refund ke response. Tidak ada refund yang tercatat untuk
// error-error ini. Akun nonaktif bisa datang dari dua tempat: ErrUserInactive dari cek awal usecase,
// atau ErrMerchantInactive bila akun dinonaktifkan di antara cek itu dan lock merchant. Keduanya
// akun pemanggil sendiri, jadi jawabannya sama (beda dengan checkout, tempat merchant adalah pihak lain).
func writeRefundError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, refund.ErrInvalidReason):
		writeError(c, http.StatusBadRequest, codeValidationError, "Alasan refund maksimal 255 karakter")
	case errors.Is(err, domain.ErrPaymentRequestNotFound):
		writeError(c, http.StatusNotFound, codePaymentNotFound, messagePaymentNotFound)
	case errors.Is(err, domain.ErrPaymentRequestAlreadyRefunded):
		writeError(c, http.StatusConflict, codePaymentRefunded, "Payment request sudah di-refund")
	case errors.Is(err, domain.ErrPaymentRequestNotRefundable):
		writeError(c, http.StatusUnprocessableEntity, codeNotRefundable,
			"Hanya payment request yang sudah dibayar yang bisa di-refund")
	case errors.Is(err, domain.ErrReferenceReused):
		// Backstop database saat catatan Redis hilang: jawabannya sama dengan middleware Idempotency.
		writeError(c, http.StatusUnprocessableEntity, codeIdempotencyReused, messageIdempotencyUsed)
	case errors.Is(err, domain.ErrUserInactive), errors.Is(err, domain.ErrMerchantInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	case errors.Is(err, domain.ErrMerchantNotFound):
		// Sama dengan create payment: kredensial lolos, tetapi profil merchant-nya tidak ada lagi.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, "Akun merchant tidak ditemukan")
	default:
		logger.FromContext(c.Request.Context()).Error("create refund failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
