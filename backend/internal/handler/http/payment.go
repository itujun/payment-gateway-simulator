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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/payment"
	"go.uber.org/zap"
)

// PaymentService adalah method usecase payment request yang dipakai handler.
type PaymentService interface {
	Create(ctx context.Context, in payment.CreateInput) (domain.PaymentRequest, error)
	GetCheckout(ctx context.Context, userID, paymentID uuid.UUID) (payment.CheckoutView, error)
	Checkout(ctx context.Context, in payment.CheckoutInput) (domain.Checkout, error)
}

// checkoutPath adalah halaman bayar di frontend (Fase 3); checkout_url = PublicAppURL + checkoutPath + id.
const checkoutPath = "/pay/"

// createPaymentRequest hanya memeriksa bentuk: amount harus string dan expires_in harus bilangan
// bulat. Aturan isi (format nominal, batas, callback) ada di usecase. Merchant sengaja tidak ada di
// body: selalu pemilik API key atau access token. Hanya amount yang wajib; validate:"optional"
// menandai field opsional untuk swag (Gin membaca tag binding, jadi tag ini tidak mengubah apa pun).
type createPaymentRequest struct {
	Amount      string `json:"amount" example:"25000.50"`
	Description string `json:"description" validate:"optional" example:"Kopi susu 2 gelas"`
	CallbackURL string `json:"callback_url" validate:"optional" example:"https://toko.example/webhook"`
	// ExpiresIn pointer supaya field yang tidak dikirim (nil, pakai 24 jam) beda dengan 0 (ditolak).
	ExpiresIn *int64 `json:"expires_in" validate:"optional" minimum:"300" maximum:"604800" example:"900"`
} //	@name	CreatePaymentRequest

// paymentRequestResponse adalah invoice yang baru dibuat. callback_url ikut dikirim supaya
// merchant tahu tujuan webhook yang dipakai (dari request atau default).
type paymentRequestResponse struct {
	PaymentID   uuid.UUID `json:"payment_id" swaggertype:"string" format:"uuid"`
	MerchantID  uuid.UUID `json:"merchant_id" swaggertype:"string" format:"uuid"`
	Amount      string    `json:"amount" example:"25000.50"`
	Currency    string    `json:"currency" example:"IDR" enums:"IDR"`
	Description *string   `json:"description" extensions:"x-nullable" example:"Kopi susu 2 gelas"`
	CallbackURL string    `json:"callback_url" example:"https://toko.example/webhook"`
	Status      string    `json:"status" example:"pending" enums:"pending"`
	// ExpiresAt adalah batas bayar: invoice hanya bisa dibayar sebelum waktu ini.
	ExpiresAt time.Time `json:"expires_at" format:"date-time"`
	CreatedAt time.Time `json:"created_at" format:"date-time"`
	// CheckoutURL adalah halaman bayar yang dibagikan merchant ke pelanggan; null bila
	// PUBLIC_APP_URL tidak diisi.
	CheckoutURL *string `json:"checkout_url" extensions:"x-nullable" example:"https://paywaysim.example/pay/0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f"`
} //	@name	PaymentRequest

func (h *paymentHandler) newPaymentRequestResponse(p domain.PaymentRequest) paymentRequestResponse {
	response := paymentRequestResponse{
		PaymentID:   p.ID,
		MerchantID:  p.MerchantID,
		Amount:      p.Amount.String(),
		Currency:    currencyIDR,
		Description: p.Description,
		CallbackURL: p.CallbackURL,
		Status:      string(p.Status),
		ExpiresAt:   p.ExpiresAt,
		CreatedAt:   p.CreatedAt,
	}
	if h.publicAppURL != "" {
		response.CheckoutURL = new(h.publicAppURL + checkoutPath + p.ID.String())
	}
	return response
}

type paymentHandler struct {
	payments PaymentService
	// publicAppURL adalah origin frontend tanpa garis miring di akhir; kosong = checkout_url null.
	publicAppURL string
}

// create menangani POST /api/v1/payments (Payment API): invoice baru untuk merchant pemilik API key.
// Dipanggil server merchant, bukan browser.
//
//	@Summary		Create a payment request (Payment API)
//	@Description	Creates a pending invoice for the merchant who owns the API key. Call it from the merchant's server only; never put the API key in a browser.
//	@Description	amount is a decimal string, e.g. "25000.50". expires_in is in seconds (300 to 604800); when omitted the invoice lasts 24 hours, and 0 is rejected.
//	@Description	callback_url overrides the merchant's default webhook URL for this invoice; without either, the request is rejected with CALLBACK_URL_REQUIRED.
//	@Description	Shares its rate limit and Idempotency-Key records with POST /merchant/payments: a retry through either route replays the stored response.
//	@Tags			payments
//	@Accept			json
//	@Produce		json
//	@Security		APIKeyAuth
//	@Param			Idempotency-Key	header		string					true	"Unique per invoice intent, e.g. your order ID; reuse it only to retry the same request"
//	@Param			request			body		createPaymentRequest	true	"Invoice amount and options"
//	@Success		201				{object}	paymentRequestResponse
//	@Header			201				{string}	Idempotent-Replayed	"true when the response is replayed from an earlier request"
//	@Failure		400				{object}	apierror.Response	"INVALID_REQUEST, VALIDATION_ERROR, IDEMPOTENCY_KEY_REQUIRED or INVALID_IDEMPOTENCY_KEY"
//	@Failure		401				{object}	apierror.Response	"UNAUTHORIZED (missing or invalid API key)"
//	@Failure		403				{object}	apierror.Response	"ACCOUNT_DISABLED"
//	@Failure		409				{object}	apierror.Response	"IDEMPOTENCY_IN_PROGRESS"
//	@Header			409				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		413				{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		422				{object}	apierror.Response	"CALLBACK_URL_REQUIRED or IDEMPOTENCY_KEY_REUSED"
//	@Failure		429				{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500				{object}	apierror.Response	"INTERNAL_ERROR"
//	@Failure		503				{object}	apierror.Response	"SERVICE_UNAVAILABLE (idempotency store is down)"
//	@Header			503				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Router			/payments [post]
func (h *paymentHandler) create(c *gin.Context) {
	h.createPayment(c)
}

// createFromDashboard menangani POST /api/v1/merchant/payments: sama dengan create, tetapi lewat
// login dashboard (JWT), karena API key tidak boleh ada di browser.
//
//	@Summary		Create a payment request (dashboard)
//	@Description	Same as POST /payments, for the merchant dashboard: authenticated with the access token instead of the API key.
//	@Description	Shares its rate limit and Idempotency-Key records with POST /payments.
//	@Tags			merchant
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			Idempotency-Key	header		string					true	"Unique per invoice intent, e.g. a UUID; reuse it only to retry the same request"
//	@Param			request			body		createPaymentRequest	true	"Invoice amount and options"
//	@Success		201				{object}	paymentRequestResponse
//	@Header			201				{string}	Idempotent-Replayed	"true when the response is replayed from an earlier request"
//	@Failure		400				{object}	apierror.Response	"INVALID_REQUEST, VALIDATION_ERROR, IDEMPOTENCY_KEY_REQUIRED or INVALID_IDEMPOTENCY_KEY"
//	@Failure		401				{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403				{object}	apierror.Response	"FORBIDDEN (not a merchant account) or ACCOUNT_DISABLED"
//	@Failure		409				{object}	apierror.Response	"IDEMPOTENCY_IN_PROGRESS"
//	@Header			409				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		413				{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		422				{object}	apierror.Response	"CALLBACK_URL_REQUIRED or IDEMPOTENCY_KEY_REUSED"
//	@Failure		429				{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500				{object}	apierror.Response	"INTERNAL_ERROR"
//	@Failure		503				{object}	apierror.Response	"SERVICE_UNAVAILABLE (idempotency store is down)"
//	@Header			503				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Router			/merchant/payments [post]
func (h *paymentHandler) createFromDashboard(c *gin.Context) {
	h.createPayment(c)
}

// createPayment adalah isi bersama kedua pintu. Identitas dari APIKeyAuth atau Auth punya bentuk
// yang sama (token.Claims), jadi handler tidak perlu tahu pintu mana yang dipakai.
func (h *paymentHandler) createPayment(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: APIKeyAuth atau Auth belum dipasang.
		logger.FromContext(ctx).Error("create payment request used without authentication")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	var req createPaymentRequest
	if !bindJSON(c, &req) {
		return
	}

	invoice, err := h.payments.Create(ctx, payment.CreateInput{
		MerchantUserID: claims.UserID,
		Amount:         req.Amount,
		Description:    req.Description,
		CallbackURL:    req.CallbackURL,
		ExpiresIn:      req.ExpiresIn,
	})
	if err != nil {
		writeCreatePaymentError(c, err)
		return
	}

	// Invoice baru adalah data milik merchant: jangan disimpan di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, h.newPaymentRequestResponse(invoice))
}

func writeCreatePaymentError(c *gin.Context, err error) {
	if writeCallbackURLError(c, err) {
		return
	}
	switch {
	case errors.Is(err, domain.ErrInvalidMoney):
		writeError(c, http.StatusBadRequest, codeValidationError, messageInvalidMoney)
	case errors.Is(err, domain.ErrInvalidAmount):
		writeError(c, http.StatusBadRequest, codeValidationError, "Nominal invoice harus lebih dari nol")
	case errors.Is(err, payment.ErrInvalidDescription):
		writeError(c, http.StatusBadRequest, codeValidationError, "Deskripsi maksimal 255 karakter")
	case errors.Is(err, payment.ErrInvalidExpiresIn):
		writeError(c, http.StatusBadRequest, codeValidationError,
			"expires_in harus antara 300 dan 604800 detik (5 menit sampai 7 hari); kosongkan untuk 24 jam")
	case errors.Is(err, payment.ErrCallbackURLRequired):
		writeError(c, http.StatusUnprocessableEntity, codeCallbackURLRequired,
			"callback_url wajib diisi, karena merchant belum punya callback default")
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	case errors.Is(err, domain.ErrMerchantNotFound):
		// Identitas sudah lolos APIKeyAuth atau Auth, tetapi profil merchant-nya tidak ada lagi:
		// sama dengan /me untuk akun yang hilang, kredensial ini tidak berguna lagi.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, "Akun merchant tidak ditemukan")
	default:
		logger.FromContext(c.Request.Context()).Error("create payment request failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}

// writeCallbackURLError menulis 400 untuk error dari callbackurl.Validate dan mengembalikan true.
// Dipakai semua tempat callback diisi (override saat create payment dan callback default merchant),
// supaya pesannya sama. Hasil false berarti err bukan error callbackurl dan belum ada yang ditulis.
func writeCallbackURLError(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, callbackurl.ErrHTTPSRequired):
		writeError(c, http.StatusBadRequest, codeValidationError, "callback_url wajib memakai https")
	case errors.Is(err, callbackurl.ErrPrivateTarget):
		writeError(c, http.StatusBadRequest, codeValidationError,
			"callback_url tidak boleh mengarah ke localhost atau alamat jaringan privat")
	case errors.Is(err, callbackurl.ErrInvalid):
		writeError(c, http.StatusBadRequest, codeValidationError,
			"callback_url harus URL http atau https lengkap dengan host, maksimal 2048 karakter, tanpa user:password")
	default:
		return false
	}
	return true
}
