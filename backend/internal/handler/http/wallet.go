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

// WalletService adalah method usecase wallet yang dipakai handler.
type WalletService interface {
	GetWallet(ctx context.Context, userID uuid.UUID) (domain.Wallet, error)
}

// currencyIDR adalah satu-satunya mata uang PayWaySim. Tetap dikirim di response, supaya
// client tidak perlu menebak, dan mata uang lain kelak tidak mengubah bentuk JSON.
const currencyIDR = "IDR"

// walletResponse adalah saldo yang dilihat client. Uang dikirim sebagai string desimal,
// bukan angka JSON, supaya JavaScript tidak membulatkannya.
type walletResponse struct {
	ID       uuid.UUID `json:"id" swaggertype:"string" format:"uuid"`
	Balance  string    `json:"balance" example:"150000.50"`
	Currency string    `json:"currency" example:"IDR" enums:"IDR"`
} //	@name	Wallet

func newWalletResponse(w domain.Wallet) walletResponse {
	return walletResponse{
		ID:       w.ID,
		Balance:  w.Balance.String(),
		Currency: currencyIDR,
	}
}

type walletHandler struct {
	wallets WalletService
}

// get menangani GET /api/v1/wallet: saldo milik pemilik access token, dibaca dari database.
//
//	@Summary		Wallet balance
//	@Description	Returns the wallet of the user who owns the access token, read fresh from the database.
//	@Description	Amounts are decimal strings with two digits, e.g. "150000.50".
//	@Tags			wallet
//	@Produce		json
//	@Security		BearerAuth
//	@Success		200	{object}	walletResponse
//	@Failure		401	{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403	{object}	apierror.Response	"FORBIDDEN (not a user account) or ACCOUNT_DISABLED"
//	@Failure		429	{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500	{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/wallet [get]
func (h *walletHandler) get(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("wallet used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	wallet, err := h.wallets.GetWallet(ctx, claims.UserID)
	switch {
	case errors.Is(err, domain.ErrWalletNotFound):
		// RequireRole sudah memastikan role user, dan setiap user punya wallet sejak register.
		// Wallet tidak ada berarti akunnya tidak ada lagi: sama dengan /me, client harus login ulang.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, "Sesi tidak valid, silakan login ulang")
		return
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
		return
	case err != nil:
		logger.FromContext(ctx).Error("get wallet failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	// Saldo adalah data pribadi: jangan disimpan di cache browser.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newWalletResponse(wallet))
}
