package middleware

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
	"github.com/itujun/payment-gateway-simulator/backend/internal/credential"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"go.uber.org/zap"
)

// MerchantByAPIKey mencari merchant pemilik API key lewat hash-nya. Dipenuhi oleh
// *postgres.MerchantRepository.
type MerchantByAPIKey interface {
	GetMerchantByAPIKeyHash(ctx context.Context, hash string) (domain.Merchant, error)
}

// APIKeyAuth mewajibkan header "Authorization: Bearer <API key>" untuk Payment API, yang
// dipanggil server merchant (bukan browser). Key dicari lewat SHA-256-nya, lalu identitas
// merchant disimpan dengan bentuk yang sama dengan Auth, jadi RequireRole, rate limit ByUser,
// dan Idempotency bekerja sama persis untuk API key maupun JWT dashboard.
//
// Berbeda dengan Auth, database selalu dibaca, karena API key tidak punya masa berlaku.
// Akibatnya akun merchant yang dinonaktifkan langsung ditolak, tanpa jeda.
func APIKeyAuth(merchants MerchantByAPIKey) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			c.Header("WWW-Authenticate", challengeMissing)
			apierror.Abort(c, http.StatusUnauthorized, apierror.CodeUnauthorized, "API key diperlukan di header Authorization: Bearer <API key>")
			return
		}
		// Token tanpa awalan API key (mis. access token JWT) pasti tidak ada di database.
		if !credential.HasAPIKeyPrefix(raw) {
			rejectAPIKey(c)
			return
		}

		ctx := c.Request.Context()
		merchant, err := merchants.GetMerchantByAPIKeyHash(ctx, credential.HashAPIKey(raw))
		switch {
		case errors.Is(err, domain.ErrMerchantNotFound):
			rejectAPIKey(c)
			return
		case errors.Is(err, domain.ErrUserInactive):
			// Repository tidak mengembalikan data akun nonaktif, jadi log tanpa ID merchant.
			logger.FromContext(ctx).Info("api key of inactive merchant")
			apierror.Abort(c, http.StatusForbidden, apierror.CodeAccountDisabled, "Akun dinonaktifkan")
			return
		case err != nil:
			// Database rusak tidak boleh menyamar jadi API key tidak valid.
			logger.FromContext(ctx).Error("look up api key failed", zap.Error(err))
			apierror.Abort(c, http.StatusInternalServerError, apierror.CodeInternalError, apierror.MessageInternalError)
			return
		}

		requestLogger := logger.FromContext(ctx).With(
			zap.String("user_id", merchant.UserID.String()),
			zap.String("merchant_id", merchant.ID.String()),
		)
		c.Request = c.Request.WithContext(logger.WithContext(ctx, requestLogger))
		c.Set(claimsKey{}, token.Claims{UserID: merchant.UserID, Role: domain.RoleMerchant})
		c.Next()
	}
}

// rejectAPIKey menjawab API key yang salah, sudah dirotasi, atau bukan API key. Nilai key tidak
// dicatat; log cukup info karena key yang salah ketik itu wajar.
func rejectAPIKey(c *gin.Context) {
	logger.FromContext(c.Request.Context()).Info("api key rejected")
	c.Header("WWW-Authenticate", challengeRejected)
	apierror.Abort(c, http.StatusUnauthorized, apierror.CodeUnauthorized, "API key tidak valid")
}
