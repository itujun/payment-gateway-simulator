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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"go.uber.org/zap"
)

// AuthService adalah method usecase auth yang dipakai handler.
// Berupa interface supaya handler bisa diuji tanpa database.
type AuthService interface {
	Register(ctx context.Context, email, password string) (domain.User, error)
	RegisterMerchant(ctx context.Context, email, password, businessName string) (auth.MerchantRegistration, error)
}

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

type authHandler struct {
	auth AuthService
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
