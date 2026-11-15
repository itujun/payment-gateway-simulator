package middleware

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"go.uber.org/zap"
)

// AccessTokenParser memeriksa access token. Dipenuhi oleh *token.Manager.
type AccessTokenParser interface {
	ParseAccessToken(raw string) (token.Claims, error)
}

// claimsKey adalah tipe privat, jadi hanya package ini yang bisa mengisi
// identitas di context; kode lain tidak bisa memalsukannya dengan key yang sama.
type claimsKey struct{}

// Nilai header WWW-Authenticate pada 401 (RFC 6750): memberi tahu client
// bahwa yang diminta adalah Bearer token, dan apakah token yang dikirim ditolak.
const (
	challengeMissing  = `Bearer`
	challengeRejected = `Bearer error="invalid_token"`
)

// Auth mewajibkan header "Authorization: Bearer <access token>" yang valid,
// lalu menyimpan identitasnya untuk RequireRole dan handler (lihat ClaimsFrom).
// Database tidak diperiksa: akun yang dinonaktifkan tetap lolos sampai
// access token-nya habis (maksimal token.AccessTokenTTL).
func Auth(parser AccessTokenParser) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			c.Header("WWW-Authenticate", challengeMissing)
			apierror.Abort(c, http.StatusUnauthorized, apierror.CodeUnauthorized, "Login diperlukan untuk mengakses resource ini")
			return
		}

		ctx := c.Request.Context()
		claims, err := parser.ParseAccessToken(raw)
		if err != nil {
			if !errors.Is(err, token.ErrInvalidToken) {
				// Kerusakan di sisi server tidak boleh menyamar jadi token tidak valid.
				logger.FromContext(ctx).Error("parse access token failed", zap.Error(err))
				apierror.Abort(c, http.StatusInternalServerError, apierror.CodeInternalError, apierror.MessageInternalError)
				return
			}
			// Token kedaluwarsa itu normal, jadi cukup info. Nilai token tidak dicatat.
			logger.FromContext(ctx).Info("access token rejected", zap.Error(err))
			c.Header("WWW-Authenticate", challengeRejected)
			apierror.Abort(c, http.StatusUnauthorized, apierror.CodeUnauthorized, "Token tidak valid atau sudah kedaluwarsa")
			return
		}

		// Log berikutnya di request ini otomatis membawa user_id.
		requestLogger := logger.FromContext(ctx).With(zap.String("user_id", claims.UserID.String()))
		c.Request = c.Request.WithContext(logger.WithContext(ctx, requestLogger))
		c.Set(claimsKey{}, claims)
		c.Next()
	}
}

// RequireRole hanya meneruskan request bila role user termasuk allowed.
// Wajib dipasang setelah Auth. Daftar role yang kosong atau tidak dikenal
// adalah bug penyusunan route, jadi langsung panic saat router dirakit (fail fast).
func RequireRole(allowed ...domain.Role) gin.HandlerFunc {
	if len(allowed) == 0 {
		panic("middleware: RequireRole needs at least one role")
	}
	for _, role := range allowed {
		if !role.Valid() {
			panic("middleware: RequireRole got unknown role " + string(role))
		}
	}

	return func(c *gin.Context) {
		claims, ok := ClaimsFrom(c)
		if !ok {
			// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
			logger.FromContext(c.Request.Context()).Error("RequireRole used without Auth")
			apierror.Abort(c, http.StatusInternalServerError, apierror.CodeInternalError, apierror.MessageInternalError)
			return
		}
		if !slices.Contains(allowed, claims.Role) {
			logger.FromContext(c.Request.Context()).Info("role not allowed", zap.String("role", string(claims.Role)))
			apierror.Abort(c, http.StatusForbidden, apierror.CodeForbidden,
				"Akun Anda tidak punya akses ke resource ini")
			return
		}
		c.Next()
	}
}

// ClaimsFrom mengembalikan identitas yang sudah diverifikasi Auth.
// ok false berarti route ini tidak dilindungi Auth.
func ClaimsFrom(c *gin.Context) (token.Claims, bool) {
	value, exists := c.Get(claimsKey{})
	if !exists {
		return token.Claims{}, false
	}
	claims, ok := value.(token.Claims)
	return claims, ok
}

// bearerToken mengambil token dari "Bearer <token>". Nama skema tidak
// membedakan huruf besar-kecil (RFC 7235), jadi "bearer" juga diterima.
func bearerToken(header string) (string, bool) {
	scheme, raw, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || raw == "" {
		return "", false
	}
	return raw, true
}
