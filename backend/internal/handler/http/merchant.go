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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/merchant"
	"go.uber.org/zap"
)

// MerchantService adalah method usecase dashboard merchant yang dipakai handler.
type MerchantService interface {
	RotateAPIKey(ctx context.Context, userID uuid.UUID) (domain.APIKey, error)
	Profile(ctx context.Context, userID uuid.UUID) (domain.Merchant, error)
	UpdateCallbackURL(ctx context.Context, userID uuid.UUID, raw string) (domain.Merchant, error)
	WebhookSecret(ctx context.Context, userID uuid.UUID) (string, error)
}

// merchantProfileResponse adalah profil merchant untuk dashboard. API key lengkap tidak pernah ada
// di sini: database hanya menyimpan hash, jadi yang bisa ditampilkan hanya prefix-nya.
type merchantProfileResponse struct {
	MerchantID   uuid.UUID `json:"merchant_id" swaggertype:"string" format:"uuid"`
	BusinessName string    `json:"business_name" example:"TokoKopi"`
	// CallbackURL adalah tujuan webhook default untuk invoice baru; null sampai merchant mengaturnya.
	CallbackURL  *string   `json:"callback_url" extensions:"x-nullable" example:"https://toko.example/webhook"`
	APIKeyPrefix string    `json:"api_key_prefix" example:"pws_sk_AbCdEfGh"`
	Balance      string    `json:"balance" example:"25000.50"`
	Currency     string    `json:"currency" example:"IDR" enums:"IDR"`
	CreatedAt    time.Time `json:"created_at" format:"date-time"`
	UpdatedAt    time.Time `json:"updated_at" format:"date-time"`
} //	@name	MerchantProfile

func newMerchantProfileResponse(m domain.Merchant) merchantProfileResponse {
	return merchantProfileResponse{
		MerchantID:   m.ID,
		BusinessName: m.BusinessName,
		CallbackURL:  m.CallbackURL,
		APIKeyPrefix: m.APIKeyPrefix,
		Balance:      m.Balance.String(),
		Currency:     currencyIDR,
		CreatedAt:    m.CreatedAt,
		UpdatedAt:    m.UpdatedAt,
	}
}

// updateCallbackURLRequest berisi callback default baru. Aturannya sama dengan override callback_url
// saat create payment; teks kosong ditolak, karena callback default tidak bisa dihapus.
type updateCallbackURLRequest struct {
	CallbackURL string `json:"callback_url" example:"https://toko.example/webhook"`
} //	@name	UpdateCallbackURLRequest

// rotatedAPIKeyResponse adalah API key baru. api_key hanya muncul di response ini; setelah itu
// dashboard hanya bisa menampilkan api_key_prefix.
type rotatedAPIKeyResponse struct {
	APIKey       string `json:"api_key" example:"pws_sk_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEfG"`
	APIKeyPrefix string `json:"api_key_prefix" example:"pws_sk_AbCdEfGh"`
} //	@name	RotatedAPIKey

// webhookSecretResponse adalah secret untuk memeriksa tanda tangan PayWaySim-Signature di setiap
// webhook. Berbeda dengan api_key, secret ini bisa dibaca lagi kapan saja dari dashboard.
type webhookSecretResponse struct {
	WebhookSecret string `json:"webhook_secret" example:"whsec_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEfG"`
} //	@name	WebhookSecret

type merchantHandler struct {
	merchants MerchantService
}

// rotateAPIKey menangani POST /api/v1/merchant/api-key/rotate: API key baru untuk merchant pemilik
// access token. Hanya lewat dashboard (JWT), bukan API key, supaya key yang hilang atau bocor tetap
// bisa diganti. Key lama langsung ditolak Payment API.
//
//	@Summary		Rotate API key
//	@Description	Issues a new API key for the merchant who owns the access token. The new key is shown only in this response;
//	@Description	the old key is rejected by the Payment API immediately. Available only from the dashboard (JWT), not with an API key.
//	@Tags			merchant
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	rotatedAPIKeyResponse
//	@Failure		401	{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403	{object}	apierror.Response	"FORBIDDEN (not a merchant account) or ACCOUNT_DISABLED"
//	@Failure		429	{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500	{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/merchant/api-key/rotate [post]
func (h *merchantHandler) rotateAPIKey(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("rotate api key used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	key, err := h.merchants.RotateAPIKey(ctx, claims.UserID)
	if err != nil {
		writeMerchantAccountError(c, err, "rotate api key failed")
		return
	}

	// Key asli tampil sekali: browser dan proxy tidak boleh menyimpannya di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, rotatedAPIKeyResponse{APIKey: key.Plaintext, APIKeyPrefix: key.Prefix})
}

// profile menangani GET /api/v1/merchant/profile: profil merchant pemilik access token.
//
//	@Summary		Get merchant profile
//	@Description	Returns the dashboard profile of the merchant who owns the access token: balance, default callback URL, and API key prefix.
//	@Description	The full API key is never returned; rotate it to get a new one.
//	@Tags			merchant
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	merchantProfileResponse
//	@Failure		401	{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403	{object}	apierror.Response	"FORBIDDEN (not a merchant account) or ACCOUNT_DISABLED"
//	@Failure		429	{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500	{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/merchant/profile [get]
func (h *merchantHandler) profile(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("merchant profile used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	profile, err := h.merchants.Profile(ctx, claims.UserID)
	if err != nil {
		writeMerchantAccountError(c, err, "get merchant profile failed")
		return
	}

	// Profil memuat saldo: jangan disimpan di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newMerchantProfileResponse(profile))
}

// updateCallbackURL menangani PATCH /api/v1/merchant/callback-url: mengganti callback default
// merchant pemilik access token, lalu menjawab dengan profil yang sudah diubah.
//
//	@Summary		Update default callback URL
//	@Description	Sets the webhook URL used by new payment requests that do not send their own callback_url. Existing payment requests keep the URL they were created with.
//	@Description	Same rules as callback_url in POST /payments: https in production, no localhost or private network targets, no user:password. It cannot be cleared.
//	@Tags			merchant
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			request	body		updateCallbackURLRequest	true	"New default callback URL"
//	@Success		200		{object}	merchantProfileResponse
//	@Failure		400		{object}	apierror.Response	"INVALID_REQUEST or VALIDATION_ERROR"
//	@Failure		401		{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403		{object}	apierror.Response	"FORBIDDEN (not a merchant account) or ACCOUNT_DISABLED"
//	@Failure		413		{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		429		{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429		{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500		{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/merchant/callback-url [patch]
func (h *merchantHandler) updateCallbackURL(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("update callback url used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	var req updateCallbackURLRequest
	if !bindJSON(c, &req) {
		return
	}

	profile, err := h.merchants.UpdateCallbackURL(ctx, claims.UserID, req.CallbackURL)
	if err != nil {
		if writeCallbackURLError(c, err) {
			return
		}
		if errors.Is(err, merchant.ErrCallbackURLEmpty) {
			writeError(c, http.StatusBadRequest, codeValidationError, "callback_url wajib diisi")
			return
		}
		writeMerchantAccountError(c, err, "update callback url failed")
		return
	}

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newMerchantProfileResponse(profile))
}

// webhookSecret menangani GET /api/v1/merchant/webhook-secret: webhook secret merchant pemilik
// access token, untuk memeriksa tanda tangan webhook di server merchant. Hanya lewat dashboard
// (JWT): API key yang bocor tidak boleh ikut membuka secret.
//
//	@Summary		Get webhook secret
//	@Description	Returns the secret the merchant's server uses to verify the PayWaySim-Signature header of every webhook
//	@Description	(HMAC-SHA256 of "<t>." + raw body). Stored encrypted, so it can be shown again at any time.
//	@Description	Available only from the dashboard (JWT), not with an API key.
//	@Tags			merchant
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	webhookSecretResponse
//	@Failure		401	{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403	{object}	apierror.Response	"FORBIDDEN (not a merchant account) or ACCOUNT_DISABLED"
//	@Failure		429	{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500	{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/merchant/webhook-secret [get]
func (h *merchantHandler) webhookSecret(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("webhook secret used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	secret, err := h.merchants.WebhookSecret(ctx, claims.UserID)
	if err != nil {
		writeMerchantAccountError(c, err, "get webhook secret failed")
		return
	}

	// Rahasia: browser dan proxy tidak boleh menyimpannya di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, webhookSecretResponse{WebhookSecret: secret})
}

// writeMerchantAccountError memetakan error akun yang sama untuk semua route dashboard merchant.
// Error lain dicatat dengan logMessage dan dijawab 500.
func writeMerchantAccountError(c *gin.Context, err error, logMessage string) {
	switch {
	case errors.Is(err, domain.ErrMerchantNotFound):
		// RequireRole sudah memastikan role merchant, dan setiap merchant punya profil sejak register.
		// Profil tidak ada berarti akunnya tidak ada lagi: sama dengan /me, client harus login ulang.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	default:
		logger.FromContext(c.Request.Context()).Error(logMessage, zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
