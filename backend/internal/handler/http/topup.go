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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
)

// simulatedTopupRequest hanya memeriksa bentuk: amount harus string. Aturan isi (format, rupiah
// utuh, batas nominal) ada di usecase. Pemilik wallet sengaja tidak ada di body: selalu pemilik
// access token, jadi field lain yang dikirim client diabaikan.
type simulatedTopupRequest struct {
	Amount string `json:"amount" example:"50000"`
} //	@name	SimulatedTopupRequest

// simulatedTopupResponse adalah struk top-up simulasi. Bentuknya sejajar dengan struk transfer.
type simulatedTopupResponse struct {
	ReferenceID uuid.UUID `json:"reference_id" swaggertype:"string" format:"uuid"`
	WalletID    uuid.UUID `json:"wallet_id" swaggertype:"string" format:"uuid"`
	Amount      string    `json:"amount" example:"50000.00"`
	// BalanceAfter adalah saldo wallet tepat setelah top-up ini.
	BalanceAfter string    `json:"balance_after" example:"150000.50"`
	Currency     string    `json:"currency" example:"IDR" enums:"IDR"`
	CreatedAt    time.Time `json:"created_at" format:"date-time"`
} //	@name	SimulatedTopup

func newSimulatedTopupResponse(t domain.SimulatedTopup) simulatedTopupResponse {
	return simulatedTopupResponse{
		ReferenceID:  t.ReferenceID,
		WalletID:     t.WalletID,
		Amount:       t.Amount.String(),
		BalanceAfter: t.BalanceAfter.String(),
		Currency:     currencyIDR,
		CreatedAt:    t.CreatedAt,
	}
}

// topupSimulated menangani POST /api/v1/wallet/topup/simulated: menambah saldo pemilik access
// token tanpa pembayaran. Jalur cadangan demo bila Midtrans Sandbox bermasalah; route hanya
// dipasang bila ENABLE_SIMULATED_TOPUP=true. Dipasang di belakang middleware Idempotency.
//
//	@Summary		Simulated instant top-up (demo only)
//	@Description	Adds balance to the caller's wallet without any payment. This is a demo fallback for when Midtrans Sandbox is unavailable,
//	@Description	and the route only exists when ENABLE_SIMULATED_TOPUP=true (otherwise 404 NOT_FOUND).
//	@Description	The amount must be whole rupiah between 10000 and 10000000, e.g. "50000" or "50000.00".
//	@Description	A retry with the same Idempotency-Key and body replays the stored 201 or 422 response instead of adding balance again.
//	@Tags			wallet
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			Idempotency-Key	header		string					true	"Unique per top-up intent, e.g. a UUID; reuse it only to retry the same request"
//	@Param			request			body		simulatedTopupRequest	true	"Top-up amount"
//	@Success		201				{object}	simulatedTopupResponse
//	@Header			201				{string}	Idempotent-Replayed	"true when the response is replayed from an earlier request"
//	@Failure		400				{object}	apierror.Response	"INVALID_REQUEST, VALIDATION_ERROR, IDEMPOTENCY_KEY_REQUIRED or INVALID_IDEMPOTENCY_KEY"
//	@Failure		401				{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403				{object}	apierror.Response	"FORBIDDEN (not a user account) or ACCOUNT_DISABLED"
//	@Failure		404				{object}	apierror.Response	"NOT_FOUND (ENABLE_SIMULATED_TOPUP is off)"
//	@Failure		409				{object}	apierror.Response	"IDEMPOTENCY_IN_PROGRESS"
//	@Header			409				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		413				{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		422				{object}	apierror.Response	"BALANCE_LIMIT_EXCEEDED or IDEMPOTENCY_KEY_REUSED"
//	@Failure		429				{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500				{object}	apierror.Response	"INTERNAL_ERROR"
//	@Failure		503				{object}	apierror.Response	"SERVICE_UNAVAILABLE (idempotency store is down)"
//	@Header			503				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Router			/wallet/topup/simulated [post]
func (h *walletHandler) topupSimulated(c *gin.Context) {
	ctx := c.Request.Context()
	claims, hasClaims := middleware.ClaimsFrom(c)
	referenceID, hasReference := middleware.ReferenceIDFrom(c)
	if !hasClaims || !hasReference {
		// Bug penyusunan route, bukan kesalahan client: Auth atau Idempotency belum dipasang.
		logger.FromContext(ctx).Error("simulated topup used without Auth or Idempotency")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	var req simulatedTopupRequest
	if !bindJSON(c, &req) {
		return
	}

	result, err := h.wallets.SimulatedTopup(ctx, wallet.SimulatedTopupInput{
		UserID:      claims.UserID,
		Amount:      req.Amount,
		ReferenceID: referenceID,
	})
	if err != nil {
		writeSimulatedTopupError(c, err)
		return
	}

	// Struk top-up memuat saldo: jangan disimpan di cache browser.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, newSimulatedTopupResponse(result))
}

// writeSimulatedTopupError memetakan error usecase top-up simulasi ke response. Status 422
// disimpan middleware Idempotency, jadi retry dengan key yang sama menerima 422 yang sama.
func writeSimulatedTopupError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidMoney):
		writeError(c, http.StatusBadRequest, codeValidationError, messageInvalidMoney)
	case errors.Is(err, domain.ErrInvalidTopupAmount):
		writeError(c, http.StatusBadRequest, codeValidationError,
			"Nominal top-up harus rupiah utuh antara Rp10.000 dan Rp10.000.000")
	case errors.Is(err, domain.ErrBalanceLimitExceeded):
		writeError(c, http.StatusUnprocessableEntity, codeBalanceLimit, "Top-up melebihi batas saldo wallet")
	case errors.Is(err, domain.ErrReferenceReused):
		// Backstop database saat catatan Redis hilang: jawabannya sama dengan middleware Idempotency.
		writeError(c, http.StatusUnprocessableEntity, codeIdempotencyReused, messageIdempotencyUsed)
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	case errors.Is(err, domain.ErrWalletNotFound):
		// Sama dengan GET /wallet: setiap user punya wallet, jadi akunnya sudah tidak ada.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
	default:
		logger.FromContext(c.Request.Context()).Error("simulated topup failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
