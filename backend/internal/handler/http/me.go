package httphandler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"go.uber.org/zap"
)

// me menangani GET /api/v1/me: profil akun pemilik access token, dibaca langsung dari database.
// Dipakai frontend untuk menampilkan profil dan memeriksa sesi saat halaman dibuka.
//
//	@Summary		Current account
//	@Description	Returns the account that owns the access token, read fresh from the database.
//	@Tags			account
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	userResponse
//	@Failure		401	{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403	{object}	apierror.Response	"ACCOUNT_DISABLED"
//	@Failure		429	{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500	{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/me [get]
func (h *authHandler) me(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("me used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	user, err := h.auth.CurrentUser(ctx, claims.UserID)
	switch {
	case errors.Is(err, domain.ErrUserNotFound):
		// Token asli tapi akunnya tidak ada lagi: sesi ini tidak berguna, client harus login ulang.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, "Sesi tidak valid, silakan login ulang")
		return
	case errors.Is(err, auth.ErrAccountDisabled):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
		return
	case err != nil:
		logger.FromContext(ctx).Error("get current user failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	// Data pribadi: browser tidak boleh menyimpan di cache, supaya tidak terbaca setelah logout.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newUserResponse(user))
}
