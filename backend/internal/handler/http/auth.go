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
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"go.uber.org/zap"
)

// AuthService adalah method usecase auth yang dipakai handler.
// Berupa interface supaya handler bisa diuji tanpa database.
type AuthService interface {
	Register(ctx context.Context, email, password string) (domain.User, error)
	RegisterMerchant(ctx context.Context, email, password, businessName string) (auth.MerchantRegistration, error)
	Login(ctx context.Context, email, password string) (auth.LoginResult, error)
	Refresh(ctx context.Context, refreshToken string) (auth.LoginResult, error)
	CurrentUser(ctx context.Context, userID uuid.UUID) (domain.User, error)
}

// refreshTokenCookie hanya dikirim browser ke route di bawah /auth (refresh dan logout),
// tidak ikut ke request API lain.
const (
	refreshTokenCookieName = "refresh_token"
	refreshTokenCookiePath = apiPrefix + "/auth"
)

type registerRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// userResponse adalah bentuk User yang boleh dilihat client: tanpa PasswordHash.
type userResponse struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

func newUserResponse(u domain.User) userResponse {
	return userResponse{ID: u.ID, Email: u.Email, Role: string(u.Role), CreatedAt: u.CreatedAt}
}

type registerMerchantRequest struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	BusinessName string `json:"business_name"`
}

// merchantResponse sengaja tanpa api_key_hash dan webhook_secret_encrypted.
type merchantResponse struct {
	ID           uuid.UUID `json:"id"`
	BusinessName string    `json:"business_name"`
	APIKeyPrefix string    `json:"api_key_prefix"`
	CreatedAt    time.Time `json:"created_at"`
}

// registerMerchantResponse memuat api_key asli: satu-satunya saat nilai ini terlihat.
type registerMerchantResponse struct {
	User     userResponse     `json:"user"`
	Merchant merchantResponse `json:"merchant"`
	APIKey   string           `json:"api_key"`
}

func newRegisterMerchantResponse(r auth.MerchantRegistration) registerMerchantResponse {
	return registerMerchantResponse{
		User: newUserResponse(r.User),
		Merchant: merchantResponse{
			ID:           r.Merchant.ID,
			BusinessName: r.Merchant.BusinessName,
			APIKeyPrefix: r.Merchant.APIKeyPrefix,
			CreatedAt:    r.Merchant.CreatedAt,
		},
		APIKey: r.APIKey,
	}
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// loginResponse dipakai login dan refresh. Sengaja tanpa refresh token: nilai itu hanya dikirim lewat cookie HttpOnly,
// supaya JavaScript di halaman (termasuk skrip XSS) tidak bisa membacanya.
type loginResponse struct {
	AccessToken string       `json:"access_token"`
	TokenType   string       `json:"token_type"`
	ExpiresIn   int          `json:"expires_in"`
	User        userResponse `json:"user"`
}

func newLoginResponse(r auth.LoginResult) loginResponse {
	return loginResponse{
		AccessToken: r.AccessToken.Token,
		TokenType:   "Bearer",
		ExpiresIn:   int(token.AccessTokenTTL / time.Second),
		User:        newUserResponse(r.User),
	}
}

type authHandler struct {
	auth          AuthService
	secureCookies bool
}

// register menangani POST /api/v1/auth/register. Validasi isi field ada di usecase,
// handler hanya memastikan body berupa JSON yang bisa dibaca.
func (h *authHandler) register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, codeInvalidRequest, "Body request harus berupa JSON yang valid")
		return
	}

	user, err := h.auth.Register(c.Request.Context(), req.Email, req.Password)
	if err != nil {
		writeRegisterError(c, err, "register failed")
		return
	}
	c.JSON(http.StatusCreated, newUserResponse(user))
}

// registerMerchant menangani POST /api/v1/auth/register/merchant.
func (h *authHandler) registerMerchant(c *gin.Context) {
	var req registerMerchantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, codeInvalidRequest, "Body request harus berupa JSON yang valid")
		return
	}

	registration, err := h.auth.RegisterMerchant(c.Request.Context(), req.Email, req.Password, req.BusinessName)
	if err != nil {
		writeRegisterError(c, err, "register merchant failed")
		return
	}
	// Response berisi API key asli, jadi browser dan proxy dilarang menyimpannya di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, newRegisterMerchantResponse(registration))
}

// login menangani POST /api/v1/auth/login.
func (h *authHandler) login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, codeInvalidRequest, "Body request harus berupa JSON yang valid")
		return
	}

	result, err := h.auth.Login(c.Request.Context(), req.Email, req.Password)
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(c, http.StatusUnauthorized, codeInvalidCredentials, "Email atau password salah")
		return
	case errors.Is(err, auth.ErrAccountDisabled):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
		return
	case err != nil:
		logger.FromContext(c.Request.Context()).Error("login failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	h.writeTokens(c, result)
}

// refresh menangani POST /api/v1/auth/refresh. Refresh token dibaca dari cookie, bukan body,
// lalu ditukar dengan access token dan refresh token baru.
func (h *authHandler) refresh(c *gin.Context) {
	refreshToken, err := c.Cookie(refreshTokenCookieName)
	if err != nil || refreshToken == "" {
		writeError(c, http.StatusUnauthorized, codeInvalidRefreshToken, messageSessionExpired)
		return
	}

	result, err := h.auth.Refresh(c.Request.Context(), refreshToken)
	switch {
	case errors.Is(err, auth.ErrRefreshTokenReused):
		// Token yang sudah dicabut dipakai lagi: tanda token dicuri. Usecase sudah mencabut
		// semua sesi user itu; log warn supaya kejadian ini bisa dipantau. Nilai token tidak dicatat.
		logger.FromContext(c.Request.Context()).Warn("refresh token reuse detected")
		h.clearRefreshTokenCookie(c)
		writeError(c, http.StatusUnauthorized, codeInvalidRefreshToken, messageSessionExpired)
		return
	case errors.Is(err, auth.ErrInvalidRefreshToken):
		h.clearRefreshTokenCookie(c)
		writeError(c, http.StatusUnauthorized, codeInvalidRefreshToken, messageSessionExpired)
		return
	case errors.Is(err, auth.ErrAccountDisabled):
		h.clearRefreshTokenCookie(c)
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
		return
	case err != nil:
		// Cookie dibiarkan: gangguan server sesaat tidak boleh memaksa user login ulang.
		logger.FromContext(c.Request.Context()).Error("refresh failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	h.writeTokens(c, result)
}

// writeTokens menulis response sukses login dan refresh: refresh token ke cookie,
// access token ke body.
func (h *authHandler) writeTokens(c *gin.Context, result auth.LoginResult) {
	h.setRefreshTokenCookie(c, result.RefreshToken.Token, int(token.RefreshTokenTTL/time.Second))
	// Response berisi access token, jadi browser dan proxy dilarang menyimpannya di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newLoginResponse(result))
}

// clearRefreshTokenCookie menyuruh browser menghapus cookie refresh token (Max-Age negatif).
func (h *authHandler) clearRefreshTokenCookie(c *gin.Context) {
	h.setRefreshTokenCookie(c, "", -1)
}

// setRefreshTokenCookie menyimpan refresh token di cookie yang tidak bisa dibaca JavaScript
// (HttpOnly) dan tidak ikut terkirim dari situs lain (SameSite=Strict). Menyimpan dan menghapus
// cookie lewat fungsi yang sama, karena browser hanya menghapus cookie dengan Name dan Path yang cocok.
func (h *authHandler) setRefreshTokenCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{ //nolint:gosec // G124 alarm palsu: Secure sengaja dari config, mati hanya di development
		Name:     refreshTokenCookieName,
		Value:    value,
		Path:     refreshTokenCookiePath,
		MaxAge:   maxAge,
		Secure:   h.secureCookies,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

// writeRegisterError memetakan error registrasi ke response. Dipakai kedua endpoint register,
// supaya pesan untuk email dan password yang sama tidak ditulis dua kali.
func writeRegisterError(c *gin.Context, err error, logMessage string) {
	switch {
	case errors.Is(err, auth.ErrInvalidEmail):
		writeError(c, http.StatusBadRequest, codeValidationError, "Format email tidak valid")
	case errors.Is(err, auth.ErrInvalidPassword):
		writeError(c, http.StatusBadRequest, codeValidationError,
			"Password harus 8-128 karakter dan memuat minimal satu huruf dan satu angka")
	case errors.Is(err, auth.ErrInvalidBusinessName):
		writeError(c, http.StatusBadRequest, codeValidationError,
			"Nama bisnis harus 2-100 karakter dan tidak boleh memuat karakter kontrol")
	case errors.Is(err, domain.ErrEmailAlreadyExists):
		writeError(c, http.StatusConflict, codeEmailAlreadyExists, "Email sudah terdaftar")
	default:
		// Detail error hanya masuk log; client cukup tahu ada kesalahan server.
		logger.FromContext(c.Request.Context()).Error(logMessage, zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
