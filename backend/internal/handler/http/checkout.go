package httphandler

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"go.uber.org/zap"
)

// checkoutPaymentResponse adalah invoice untuk halaman bayar. Tanpa callback_url dan merchant_id:
// detail integrasi merchant bukan urusan pembayar.
type checkoutPaymentResponse struct {
	PaymentID    uuid.UUID `json:"payment_id" swaggertype:"string" format:"uuid"`
	MerchantName string    `json:"merchant_name" example:"TokoKopi"`
	Amount       string    `json:"amount" example:"25000.50"`
	Currency     string    `json:"currency" example:"IDR" enums:"IDR"`
	Description  *string   `json:"description" extensions:"x-nullable" example:"Kopi susu 2 gelas"`
	// Status efektif: pending yang sudah lewat expires_at dikirim expired.
	Status    string     `json:"status" example:"pending" enums:"pending,paid,expired,refunded"`
	ExpiresAt time.Time  `json:"expires_at" format:"date-time"`
	PaidAt    *time.Time `json:"paid_at" extensions:"x-nullable" format:"date-time"`
	// PaidByMe true bila invoice dibayar oleh user pemilik access token.
	PaidByMe bool `json:"paid_by_me" example:"false"`
} //	@name	CheckoutPayment

// getCheckout menangani GET /api/v1/payments/:id: invoice untuk halaman bayar (role user).
//
//	@Summary		Get a payment request for checkout
//	@Description	Returns the invoice shown on the checkout page: merchant name, amount, and status. Any user account holding the link may open it.
//	@Description	status is effective: a pending invoice past expires_at is returned as expired even before the expiry scanner marks it.
//	@Tags			payments
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Payment request ID"	format(uuid)
//	@Success		200	{object}	checkoutPaymentResponse
//	@Failure		400	{object}	apierror.Response	"VALIDATION_ERROR (id is not a UUID)"
//	@Failure		401	{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403	{object}	apierror.Response	"FORBIDDEN (not a user account)"
//	@Failure		404	{object}	apierror.Response	"PAYMENT_NOT_FOUND"
//	@Failure		429	{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500	{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/payments/{id} [get]
func (h *paymentHandler) getCheckout(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("get checkout used without authentication")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	paymentID, ok := paymentIDParam(c)
	if !ok {
		return
	}

	view, err := h.payments.GetCheckout(ctx, claims.UserID, paymentID)
	switch {
	case errors.Is(err, domain.ErrPaymentRequestNotFound):
		writeError(c, http.StatusNotFound, codePaymentNotFound, messagePaymentNotFound)
		return
	case err != nil:
		logger.FromContext(ctx).Error("get checkout failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	invoice := view.Invoice
	// Status dan paid_by_me bergantung pada siapa dan kapan halaman dibuka: jangan disimpan di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, checkoutPaymentResponse{
		PaymentID:    invoice.ID,
		MerchantName: view.MerchantName,
		Amount:       invoice.Amount.String(),
		Currency:     currencyIDR,
		Description:  invoice.Description,
		Status:       string(invoice.Status),
		ExpiresAt:    invoice.ExpiresAt,
		PaidAt:       invoice.PaidAt,
		PaidByMe:     view.PaidByMe,
	})
}

// paymentIDParam membaca :id sebagai UUID; selain UUID dijawab 400 di sini.
func paymentIDParam(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		writeError(c, http.StatusBadRequest, codeValidationError, "ID payment request harus UUID")
		return uuid.Nil, false
	}
	return id, true
}
