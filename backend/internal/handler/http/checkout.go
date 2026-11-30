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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/payment"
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

// checkoutResultResponse adalah struk pembayaran invoice. balance_after adalah saldo wallet pembayar
// tepat setelah membayar; retry pembayaran yang sama mengembalikan struk yang sama.
type checkoutResultResponse struct {
	PaymentID    uuid.UUID `json:"payment_id" swaggertype:"string" format:"uuid"`
	Status       string    `json:"status" example:"paid" enums:"paid"`
	Amount       string    `json:"amount" example:"25000.50"`
	Currency     string    `json:"currency" example:"IDR" enums:"IDR"`
	PaidAt       time.Time `json:"paid_at" format:"date-time"`
	ReferenceID  uuid.UUID `json:"reference_id" swaggertype:"string" format:"uuid"`
	WalletID     uuid.UUID `json:"wallet_id" swaggertype:"string" format:"uuid"`
	BalanceAfter string    `json:"balance_after" example:"74999.50"`
} //	@name	CheckoutResult

func newCheckoutResultResponse(result domain.Checkout) checkoutResultResponse {
	invoice := result.Invoice
	response := checkoutResultResponse{
		PaymentID:    invoice.ID,
		Status:       string(invoice.Status),
		Amount:       invoice.Amount.String(),
		Currency:     currencyIDR,
		ReferenceID:  result.ReferenceID,
		WalletID:     result.WalletID,
		BalanceAfter: result.BalanceAfter.String(),
	}
	// Invoice paid selalu punya PaidAt (dijaga CHECK chk_payment_requests_paid).
	if invoice.PaidAt != nil {
		response.PaidAt = *invoice.PaidAt
	}
	return response
}

// pay menangani POST /api/v1/payments/:id/pay: membayar invoice dengan saldo wallet pemilik access
// token. Dipasang di belakang middleware Idempotency, yang memberi reference_id.
//
//	@Summary		Pay a payment request with wallet balance
//	@Description	Pays the invoice in one database transaction: the caller's wallet is debited, the merchant's balance is credited, and the invoice becomes paid. No request body.
//	@Description	Paying an invoice the caller already paid returns the original receipt (201) without moving money again, even with a new Idempotency-Key.
//	@Description	A retry with the same Idempotency-Key replays the stored 201 or 422 response.
//	@Tags			payments
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id				path		string	true	"Payment request ID"	format(uuid)
//	@Param			Idempotency-Key	header		string	true	"Unique per payment attempt, e.g. a UUID; reuse it only to retry the same request"
//	@Success		201				{object}	checkoutResultResponse
//	@Header			201				{string}	Idempotent-Replayed	"true when the response is replayed from an earlier request"
//	@Failure		400				{object}	apierror.Response	"VALIDATION_ERROR (id is not a UUID), IDEMPOTENCY_KEY_REQUIRED or INVALID_IDEMPOTENCY_KEY"
//	@Failure		401				{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403				{object}	apierror.Response	"FORBIDDEN (not a user account) or ACCOUNT_DISABLED"
//	@Failure		404				{object}	apierror.Response	"PAYMENT_NOT_FOUND"
//	@Failure		409				{object}	apierror.Response	"PAYMENT_ALREADY_PAID (by another user, or refunded) or IDEMPOTENCY_IN_PROGRESS"
//	@Header			409				{integer}	Retry-After			"Seconds to wait before retrying (IDEMPOTENCY_IN_PROGRESS only)"
//	@Failure		413				{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		422				{object}	apierror.Response	"PAYMENT_EXPIRED, INSUFFICIENT_BALANCE, MERCHANT_INACTIVE, BALANCE_LIMIT_EXCEEDED or IDEMPOTENCY_KEY_REUSED"
//	@Failure		429				{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500				{object}	apierror.Response	"INTERNAL_ERROR"
//	@Failure		503				{object}	apierror.Response	"SERVICE_UNAVAILABLE (idempotency store is down)"
//	@Header			503				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Router			/payments/{id}/pay [post]
func (h *paymentHandler) pay(c *gin.Context) {
	ctx := c.Request.Context()
	claims, hasClaims := middleware.ClaimsFrom(c)
	referenceID, hasReference := middleware.ReferenceIDFrom(c)
	if !hasClaims || !hasReference {
		// Bug penyusunan route, bukan kesalahan client: Auth atau Idempotency belum dipasang.
		logger.FromContext(ctx).Error("pay used without Auth or Idempotency")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	paymentID, ok := paymentIDParam(c)
	if !ok {
		return
	}

	result, err := h.payments.Checkout(ctx, payment.CheckoutInput{
		UserID:      claims.UserID,
		PaymentID:   paymentID,
		ReferenceID: referenceID,
	})
	if err != nil {
		writeCheckoutError(c, err)
		return
	}

	// Struk memuat saldo: jangan disimpan di cache browser.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, newCheckoutResultResponse(result))
}

// writeCheckoutError memetakan error checkout ke response. 422 disimpan middleware Idempotency
// (retry dengan key yang sama menerima 422 yang sama), 404 dan 409 tidak: keadaan itu bisa berubah
// (mis. invoice yang dibayar orang lain di-refund), jadi key yang sama boleh dipakai lagi.
func writeCheckoutError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrPaymentRequestNotFound):
		writeError(c, http.StatusNotFound, codePaymentNotFound, messagePaymentNotFound)
	case errors.Is(err, domain.ErrPaymentRequestAlreadyPaid):
		writeError(c, http.StatusConflict, codePaymentAlreadyPaid, "Payment request sudah dibayar")
	case errors.Is(err, domain.ErrPaymentRequestExpired):
		writeError(c, http.StatusUnprocessableEntity, codePaymentExpired, "Payment request sudah kedaluwarsa")
	case errors.Is(err, domain.ErrInsufficientBalance):
		writeError(c, http.StatusUnprocessableEntity, codeInsufficientBalance, "Saldo tidak mencukupi")
	case errors.Is(err, domain.ErrMerchantInactive):
		// Akun merchant milik orang lain: pembayar cukup tahu pembayaran tidak bisa diterima.
		writeError(c, http.StatusUnprocessableEntity, codeMerchantInactive, "Merchant sedang tidak dapat menerima pembayaran")
	case errors.Is(err, domain.ErrBalanceLimitExceeded):
		writeError(c, http.StatusUnprocessableEntity, codeBalanceLimit, "Pembayaran melebihi batas saldo merchant")
	case errors.Is(err, domain.ErrReferenceReused):
		// Backstop database saat catatan Redis hilang: jawabannya sama dengan middleware Idempotency.
		writeError(c, http.StatusUnprocessableEntity, codeIdempotencyReused, messageIdempotencyUsed)
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	case errors.Is(err, domain.ErrWalletNotFound):
		// Sama dengan GET /wallet: setiap user punya wallet, jadi akunnya sudah tidak ada.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
	default:
		logger.FromContext(c.Request.Context()).Error("checkout failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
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
