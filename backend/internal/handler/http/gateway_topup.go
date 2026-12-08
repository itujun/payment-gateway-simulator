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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
)

// TopupService membuat top-up lewat Midtrans dan memproses notifikasinya. Di production diisi
// *wallet.TopupService.
type TopupService interface {
	CreateTopup(ctx context.Context, in wallet.TopupInput) (wallet.TopupResult, error)
	GetTopup(ctx context.Context, userID, topupID uuid.UUID) (wallet.TopupResult, error)
	HandleNotification(ctx context.Context, body []byte) (wallet.NotificationResult, error)
}

type topupHandler struct {
	topups TopupService
}

// topupRequest hanya memeriksa bentuk: amount harus string. Aturan isi (format, rupiah utuh,
// batas nominal) ada di usecase dan sama dengan top-up simulasi. Pemilik wallet sengaja tidak
// ada di body: selalu pemilik access token.
type topupRequest struct {
	Amount string `json:"amount" example:"50000"`
} //	@name	TopupRequest

// topupResponse adalah top-up pending beserta sesi pembayarannya. Saldo belum berubah, jadi
// tidak ada balance_after: saldo baru bertambah setelah pembayaran terverifikasi.
type topupResponse struct {
	TopupID uuid.UUID `json:"topup_id" swaggertype:"string" format:"uuid"`
	// OrderID adalah nomor pesanan di Midtrans (sama dengan topup_id).
	OrderID  string `json:"order_id" example:"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f"`
	Amount   string `json:"amount" example:"50000.00"`
	Currency string `json:"currency" example:"IDR" enums:"IDR"`
	Status   string `json:"status" example:"pending" enums:"pending"`
	// SnapToken dipakai popup snap.js; RedirectURL membuka halaman pembayaran Midtrans.
	SnapToken   string `json:"snap_token" example:"66e4fa55-fdac-4ef9-91b5-733b97d1b862"`
	RedirectURL string `json:"redirect_url" example:"https://app.sandbox.midtrans.com/snap/v4/redirection/66e4fa55-fdac-4ef9-91b5-733b97d1b862"`
	// ExpiresAt adalah batas bayar di halaman Midtrans (60 menit setelah top-up dibuat).
	ExpiresAt time.Time `json:"expires_at" format:"date-time"`
	CreatedAt time.Time `json:"created_at" format:"date-time"`
} //	@name	Topup

func newTopupResponse(r wallet.TopupResult) topupResponse {
	return topupResponse{
		TopupID:     r.Topup.ID,
		OrderID:     r.Topup.OrderID,
		Amount:      r.Topup.Amount.String(),
		Currency:    currencyIDR,
		Status:      string(r.Topup.Status),
		SnapToken:   r.Session.Token,
		RedirectURL: r.Session.RedirectURL,
		ExpiresAt:   r.ExpiresAt,
		CreatedAt:   r.Topup.CreatedAt,
	}
}

// create menangani POST /api/v1/wallet/topup: membuat top-up pending dan sesi pembayaran Midtrans
// Snap untuk pemilik access token. Route hanya dipasang bila top-up Midtrans menyala.
//
//	@Summary		Create a Midtrans top-up
//	@Description	Creates a pending top-up and a Midtrans Snap payment session for the caller's wallet. The balance does not change yet:
//	@Description	it is credited only after Midtrans confirms the payment. Open redirect_url to pay; the session expires at expires_at (60 minutes).
//	@Description	The amount must be whole rupiah between 10000 and 10000000, e.g. "50000" or "50000.00".
//	@Description	No Idempotency-Key: a retry only creates another pending top-up. The route only exists when Midtrans is configured (otherwise 404 NOT_FOUND).
//	@Tags			wallet
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			request	body		topupRequest	true	"Top-up amount"
//	@Success		201		{object}	topupResponse
//	@Failure		400		{object}	apierror.Response	"INVALID_REQUEST or VALIDATION_ERROR"
//	@Failure		401		{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403		{object}	apierror.Response	"FORBIDDEN (not a user account) or ACCOUNT_DISABLED"
//	@Failure		404		{object}	apierror.Response	"NOT_FOUND (Midtrans is not configured)"
//	@Failure		413		{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		429		{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429		{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500		{object}	apierror.Response	"INTERNAL_ERROR"
//	@Failure		502		{object}	apierror.Response	"PAYMENT_GATEWAY_ERROR (Midtrans failed; the top-up is marked failed, create a new one)"
//	@Router			/wallet/topup [post]
func (h *topupHandler) create(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("create topup used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	var req topupRequest
	if !bindJSON(c, &req) {
		return
	}

	result, err := h.topups.CreateTopup(ctx, wallet.TopupInput{UserID: claims.UserID, Amount: req.Amount})
	if err != nil {
		writeTopupError(c, err)
		return
	}

	// Link pembayaran milik satu user: jangan disimpan di cache browser.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, newTopupResponse(result))
}

// topupStatusResponse adalah status satu top-up Midtrans. Sengaja tanpa snap_token dan
// redirect_url: endpoint ini untuk memantau, link pembayaran hanya diberikan saat top-up dibuat.
type topupStatusResponse struct {
	TopupID  uuid.UUID `json:"topup_id" swaggertype:"string" format:"uuid"`
	OrderID  string    `json:"order_id" example:"0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f"`
	Amount   string    `json:"amount" example:"50000.00"`
	Currency string    `json:"currency" example:"IDR" enums:"IDR"`
	// Status pending bisa berubah; paid, failed, dan expired sudah final.
	Status    string    `json:"status" example:"paid" enums:"pending,paid,failed,expired"`
	ExpiresAt time.Time `json:"expires_at" format:"date-time"`
	// PaidAt null kecuali status paid.
	PaidAt    *time.Time `json:"paid_at" format:"date-time" extensions:"x-nullable"`
	CreatedAt time.Time  `json:"created_at" format:"date-time"`
} //	@name	TopupStatus

func newTopupStatusResponse(r wallet.TopupResult) topupStatusResponse {
	return topupStatusResponse{
		TopupID:   r.Topup.ID,
		OrderID:   r.Topup.OrderID,
		Amount:    r.Topup.Amount.String(),
		Currency:  currencyIDR,
		Status:    string(r.Topup.Status),
		ExpiresAt: r.ExpiresAt,
		PaidAt:    r.Topup.PaidAt,
		CreatedAt: r.Topup.CreatedAt,
	}
}

// get menangani GET /api/v1/wallet/topups/{id}: status top-up milik pemilik access token. Halaman
// status frontend memanggilnya berulang sampai status bukan pending.
//
//	@Summary		Get a Midtrans top-up status
//	@Description	Returns the status of one of the caller's top-ups: pending can still change; paid, failed, and expired are final.
//	@Description	A top-up that belongs to another user is answered exactly like one that does not exist (404 TOPUP_NOT_FOUND).
//	@Description	The payment link is not repeated here. The route only exists when Midtrans is configured (otherwise 404 NOT_FOUND).
//	@Tags			wallet
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Top-up ID (topup_id, same as order_id)"	format(uuid)
//	@Success		200	{object}	topupStatusResponse
//	@Header			200	{string}	Cache-Control		"no-store"
//	@Failure		400	{object}	apierror.Response	"VALIDATION_ERROR"
//	@Failure		401	{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403	{object}	apierror.Response	"FORBIDDEN (not a user account)"
//	@Failure		404	{object}	apierror.Response	"TOPUP_NOT_FOUND, or NOT_FOUND (Midtrans is not configured)"
//	@Failure		429	{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500	{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/wallet/topups/{id} [get]
func (h *topupHandler) get(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		logger.FromContext(ctx).Error("get topup used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		writeError(c, http.StatusBadRequest, codeValidationError, "ID top-up harus UUID")
		return
	}

	result, err := h.topups.GetTopup(ctx, claims.UserID, id)
	switch {
	case errors.Is(err, domain.ErrTopupNotFound):
		writeError(c, http.StatusNotFound, codeTopupNotFound, "Top-up tidak ditemukan")
		return
	case err != nil:
		logger.FromContext(ctx).Error("get topup failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	// Status berubah saat pembayaran masuk: jangan disimpan di cache browser.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newTopupStatusResponse(result))
}

// writeTopupError memetakan error usecase top-up Midtrans ke response.
func writeTopupError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidMoney):
		writeError(c, http.StatusBadRequest, codeValidationError, messageInvalidMoney)
	case errors.Is(err, domain.ErrInvalidTopupAmount):
		writeError(c, http.StatusBadRequest, codeValidationError, messageInvalidTopupAmount)
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	case errors.Is(err, domain.ErrWalletNotFound):
		// Sama dengan GET /wallet: setiap user punya wallet, jadi akunnya sudah tidak ada.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
	case errors.Is(err, domain.ErrPaymentGatewayUnavailable):
		// Detail Midtrans (status, error_messages) hanya di log, bukan untuk client.
		logger.FromContext(c.Request.Context()).Error("create topup: payment gateway failed", zap.Error(err))
		writeError(c, http.StatusBadGateway, codePaymentGateway,
			"Layanan pembayaran sedang bermasalah, silakan coba lagi beberapa saat lagi")
	default:
		logger.FromContext(c.Request.Context()).Error("create topup failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
