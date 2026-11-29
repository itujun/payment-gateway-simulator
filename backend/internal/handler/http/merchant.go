package httphandler

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"go.uber.org/zap"
)

// MerchantService adalah method usecase dashboard merchant yang dipakai handler.
type MerchantService interface {
	RotateAPIKey(ctx context.Context, userID uuid.UUID) (domain.APIKey, error)
}

// rotatedAPIKeyResponse adalah API key baru. api_key hanya muncul di response ini; setelah itu
// dashboard hanya bisa menampilkan api_key_prefix.
type rotatedAPIKeyResponse struct {
	APIKey       string `json:"api_key" example:"pws_sk_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEfG"`
	APIKeyPrefix string `json:"api_key_prefix" example:"pws_sk_AbCdEfGh"`
} //	@name	RotatedAPIKey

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
	switch {
	case errors.Is(err, domain.ErrMerchantNotFound):
		// RequireRole sudah memastikan role merchant, dan setiap merchant punya profil sejak register.
		// Profil tidak ada berarti akunnya tidak ada lagi: sama dengan /me, client harus login ulang.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
		return
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
		return
	case err != nil:
		logger.FromContext(ctx).Error("rotate api key failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	// Key asli tampil sekali: browser dan proxy tidak boleh menyimpannya di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, rotatedAPIKeyResponse{APIKey: key.Plaintext, APIKeyPrefix: key.Prefix})
}
