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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/admin"
	"go.uber.org/zap"
)

// AdminService adalah usecase panel admin yang dipakai handler. Di production diisi *admin.Service.
type AdminService interface {
	ListAccounts(ctx context.Context, in admin.ListAccountsInput) (admin.AccountPage, error)
}

// accountMerchantResponse adalah profil merchant di daftar akun admin.
type accountMerchantResponse struct {
	ID           uuid.UUID `json:"id" swaggertype:"string" format:"uuid"`
	BusinessName string    `json:"business_name" example:"TokoKopi"`
	Balance      string    `json:"balance" example:"25000.50"`
	Currency     string    `json:"currency" example:"IDR" enums:"IDR"`
} //	@name	AdminAccountMerchant

// accountResponse adalah satu akun di daftar admin. wallet terisi untuk role user, merchant terisi
// untuk role merchant, dan keduanya null untuk admin.
type accountResponse struct {
	ID        uuid.UUID                `json:"id" swaggertype:"string" format:"uuid"`
	Email     string                   `json:"email" example:"budi@example.com"`
	Role      string                   `json:"role" enums:"user,merchant,admin"`
	IsActive  bool                     `json:"is_active"`
	CreatedAt time.Time                `json:"created_at" format:"date-time"`
	UpdatedAt time.Time                `json:"updated_at" format:"date-time"`
	Wallet    *walletResponse          `json:"wallet" extensions:"x-nullable"`
	Merchant  *accountMerchantResponse `json:"merchant" extensions:"x-nullable"`
} //	@name	AdminAccount

// accountPageResponse adalah satu halaman daftar akun, terbaru lebih dulu.
type accountPageResponse struct {
	// Data selalu array, juga saat kosong, supaya client tidak perlu memeriksa null.
	Data []accountResponse `json:"data"`
	// NextCursor null berarti halaman terakhir. Selain itu kirim sebagai query cursor untuk halaman berikutnya.
	NextCursor *string `json:"next_cursor" extensions:"x-nullable" example:"MjAyNi0xMi0wMlQwMzowMDowMC41Wl8wMTk2YjNmMi03YzFlLTdkNGEtOWUxZi0zYTViNmM3ZDhlOWY"`
} //	@name	AdminAccountPage

func newAccountPageResponse(page admin.AccountPage) accountPageResponse {
	data := make([]accountResponse, len(page.Accounts))
	for i, a := range page.Accounts {
		data[i] = accountResponse{
			ID:        a.ID,
			Email:     a.Email,
			Role:      string(a.Role),
			IsActive:  a.IsActive,
			CreatedAt: a.CreatedAt,
			UpdatedAt: a.UpdatedAt,
		}
		if w := a.Wallet; w != nil {
			data[i].Wallet = &walletResponse{ID: w.ID, Balance: w.Balance.String(), Currency: currencyIDR}
		}
		if m := a.Merchant; m != nil {
			data[i].Merchant = &accountMerchantResponse{
				ID: m.ID, BusinessName: m.BusinessName, Balance: m.Balance.String(), Currency: currencyIDR,
			}
		}
	}
	res := accountPageResponse{Data: data}
	if page.NextCursor != "" {
		res.NextCursor = &page.NextCursor
	}
	return res
}

type adminHandler struct {
	admin AdminService
}

// listAccounts menangani GET /api/v1/admin/users: semua akun platform, satu halaman per request.
//
//	@Summary		List accounts (admin)
//	@Description	Returns every account of the platform, newest first, one page at a time, with the wallet of a user or the merchant profile of a merchant. Disabled accounts are included.
//	@Description	q matches part of the email, case-insensitive; % and _ are matched literally. To get the next page, send next_cursor from the previous page as cursor, with the same role and q.
//	@Tags			admin
//	@Produce		json
//	@Security		BearerAuth
//	@Param			role	query		string	false	"Only accounts with this role"	Enums(user, merchant, admin)
//	@Param			q		query		string	false	"Part of the email"				maxLength(254)
//	@Param			limit	query		integer	false	"Accounts per page"				minimum(1)	maximum(100)	default(20)
//	@Param			cursor	query		string	false	"next_cursor from the previous page; omit for the first page"
//	@Success		200		{object}	accountPageResponse
//	@Failure		400		{object}	apierror.Response	"VALIDATION_ERROR"
//	@Failure		401		{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403		{object}	apierror.Response	"FORBIDDEN (not an admin account) or ACCOUNT_DISABLED"
//	@Failure		429		{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429		{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500		{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/admin/users [get]
func (h *adminHandler) listAccounts(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("list accounts used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	page, err := h.admin.ListAccounts(ctx, admin.ListAccountsInput{
		AdminUserID: claims.UserID,
		Role:        c.Query("role"),
		Query:       c.Query("q"),
		Limit:       c.Query("limit"),
		Cursor:      c.Query("cursor"),
	})
	if err != nil {
		if writePageError(c, err) {
			return
		}
		writeAdminError(c, err, "list accounts failed")
		return
	}

	// Saldo dan status akun berubah setiap saat: jangan disimpan di cache.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newAccountPageResponse(page))
}

// writeAdminError memetakan error panel admin ke response. Error query daftar (limit, cursor)
// dipetakan writePageError lebih dulu.
func writeAdminError(c *gin.Context, err error, logMessage string) {
	switch {
	case errors.Is(err, admin.ErrInvalidRoleFilter):
		writeError(c, http.StatusBadRequest, codeValidationError, "role harus user, merchant, atau admin")
	case errors.Is(err, admin.ErrInvalidEmailQuery):
		writeError(c, http.StatusBadRequest, codeValidationError, "q maksimal 254 karakter")
	case errors.Is(err, domain.ErrUserNotFound):
		// RequireRole sudah lolos, jadi token sah tetapi akunnya tidak ada lagi: sama dengan /me.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	default:
		logger.FromContext(c.Request.Context()).Error(logMessage, zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
