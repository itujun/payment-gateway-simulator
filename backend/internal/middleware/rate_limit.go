package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
	"go.uber.org/zap"
)

// Limiter mencatat request dan memutuskan apakah masih dalam jatah. Dipenuhi oleh *ratelimit.Limiter.
type Limiter interface {
	Allow(ctx context.Context, rule ratelimit.Rule, subject string) (ratelimit.Result, error)
}

// Subject menentukan siapa yang dihitung, mis. IP atau user. ok false berarti request ini
// tidak bisa dihitung dengan subjek tersebut, jadi rule dilewati.
type Subject func(c *gin.Context) (key string, ok bool)

// RateLimit menolak request dengan 429 + Retry-After bila subjek sudah menghabiskan jatah rule.
// Bila Redis gagal, request tetap dilayani (fail open) dan kegagalannya dicatat.
// Rule yang tidak valid adalah bug penyusunan route, jadi langsung panic saat router dirakit.
func RateLimit(limiter Limiter, rule ratelimit.Rule, subject Subject) gin.HandlerFunc {
	if err := rule.Validate(); err != nil {
		panic("middleware: RateLimit got invalid rule: " + err.Error())
	}

	return func(c *gin.Context) {
		key, ok := subject(c)
		if !ok {
			c.Next()
			return
		}

		ctx := c.Request.Context()
		result, err := limiter.Allow(ctx, rule, key)
		if err != nil {
			logger.FromContext(ctx).Error("rate limit check failed", zap.String("rule", rule.Name), zap.Error(err))
			c.Next()
			return
		}
		if !result.Allowed {
			// Subjek tidak dicatat: bisa berupa hash email. IP sudah ada di log request.
			logger.FromContext(ctx).Info("rate limited", zap.String("rule", rule.Name))
			c.Header("Retry-After", strconv.Itoa(retryAfterSeconds(result.RetryAfter)))
			apierror.Abort(c, http.StatusTooManyRequests, apierror.CodeRateLimited, "Terlalu banyak request, coba lagi nanti")
			return
		}
		c.Next()
	}
}

// retryAfterSeconds membulatkan ke atas, minimal 1 detik: client yang menunggu
// sesuai header tidak boleh datang sedikit terlalu cepat lalu ditolak lagi.
func retryAfterSeconds(wait time.Duration) int {
	return max(1, int(math.Ceil(wait.Seconds())))
}

// ByClientIP menghitung per IP klien. X-Forwarded-For hanya dipercaya bila
// request datang dari TRUSTED_PROXIES, jadi client tidak bisa memalsukan IP-nya.
func ByClientIP(c *gin.Context) (string, bool) {
	return c.ClientIP(), true
}

// ByUser menghitung per user yang login. Wajib dipasang setelah Auth; tanpa Auth,
// rule dilewati dan bug penyusunan route itu dicatat.
func ByUser(c *gin.Context) (string, bool) {
	claims, ok := ClaimsFrom(c)
	if !ok {
		logger.FromContext(c.Request.Context()).Error("ByUser used without Auth")
		return "", false
	}
	return claims.UserID.String(), true
}

// ByEmail menghitung per email di body JSON (field "email"), untuk login: penyerang yang
// berganti-ganti IP tetap dibatasi per akun. Body yang tidak bisa dibaca, bukan JSON,
// atau tanpa email tidak dihitung; handler yang akan menolaknya.
// Key berupa hash SHA-256, supaya email tidak tersimpan di Redis dan panjang key tetap.
func ByEmail(c *gin.Context) (string, bool) {
	original := c.Request.Body
	data, err := io.ReadAll(original)
	// Handler membaca ulang dari awal: bagian yang sudah terbaca, lalu sisa body asli.
	// Bila pembacaan gagal (mis. melebihi BodyLimit), body asli mengulang error yang sama.
	c.Request.Body = replayedBody{Reader: io.MultiReader(bytes.NewReader(data), original), Closer: original}
	if err != nil {
		return "", false
	}

	var payload struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return "", false
	}
	email := domain.NormalizeEmail(payload.Email)
	if email == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(email))
	return hex.EncodeToString(sum[:]), true
}

// replayedBody membaca dari Reader, tapi menutup body asli.
type replayedBody struct {
	io.Reader
	io.Closer
}
