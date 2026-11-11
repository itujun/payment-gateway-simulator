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
	switch {
	case err == nil:
		c.JSON(http.StatusCreated, newUserResponse(user))
	case errors.Is(err, auth.ErrInvalidEmail):
		writeError(c, http.StatusBadRequest, codeValidationError, "Format email tidak valid")
	case errors.Is(err, auth.ErrInvalidPassword):
		writeError(c, http.StatusBadRequest, codeValidationError,
			"Password harus 8-128 karakter dan memuat minimal satu huruf dan satu angka")
	case errors.Is(err, domain.ErrEmailAlreadyExists):
		writeError(c, http.StatusConflict, codeEmailAlreadyExists, "Email sudah terdaftar")
	default:
		// Detail error hanya masuk log; client cukup tahu ada kesalahan server.
		logger.FromContext(c.Request.Context()).Error("register failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
