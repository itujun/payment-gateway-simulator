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
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
)

// WalletService adalah method usecase wallet yang dipakai handler.
type WalletService interface {
	GetWallet(ctx context.Context, userID uuid.UUID) (domain.Wallet, error)
	Transfer(ctx context.Context, in wallet.TransferInput) (domain.Transfer, error)
	SimulatedTopup(ctx context.Context, in wallet.SimulatedTopupInput) (domain.SimulatedTopup, error)
	ListTransactions(ctx context.Context, in wallet.ListTransactionsInput) (wallet.TransactionPage, error)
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

	userWallet, err := h.wallets.GetWallet(ctx, claims.UserID)
	switch {
	case errors.Is(err, domain.ErrWalletNotFound):
		// RequireRole sudah memastikan role user, dan setiap user punya wallet sejak register.
		// Wallet tidak ada berarti akunnya tidak ada lagi: sama dengan /me, client harus login ulang.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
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
	c.JSON(http.StatusOK, newWalletResponse(userWallet))
}

// transferRequest hanya memeriksa bentuk: to_wallet_id harus UUID dan amount harus string.
// Aturan isi (format nominal, lebih dari nol) ada di usecase. Pengirim sengaja tidak ada di
// body: selalu pemilik access token, jadi field lain yang dikirim client diabaikan.
type transferRequest struct {
	ToWalletID uuid.UUID `json:"to_wallet_id" swaggertype:"string" format:"uuid"`
	Amount     string    `json:"amount" example:"50000.00"`
} //	@name	TransferRequest

// transferResponse adalah struk transfer. Saldo penerima sengaja tidak ada: pengirim tidak
// berhak tahu saldo orang lain.
type transferResponse struct {
	ReferenceID  uuid.UUID `json:"reference_id" swaggertype:"string" format:"uuid"`
	FromWalletID uuid.UUID `json:"from_wallet_id" swaggertype:"string" format:"uuid"`
	ToWalletID   uuid.UUID `json:"to_wallet_id" swaggertype:"string" format:"uuid"`
	Amount       string    `json:"amount" example:"50000.00"`
	// BalanceAfter adalah saldo pengirim tepat setelah transfer ini.
	BalanceAfter string    `json:"balance_after" example:"100000.50"`
	Currency     string    `json:"currency" example:"IDR" enums:"IDR"`
	CreatedAt    time.Time `json:"created_at" format:"date-time"`
} //	@name	Transfer

func newTransferResponse(t domain.Transfer) transferResponse {
	return transferResponse{
		ReferenceID:  t.ReferenceID,
		FromWalletID: t.SenderWalletID,
		ToWalletID:   t.RecipientWalletID,
		Amount:       t.Amount.String(),
		BalanceAfter: t.SenderBalanceAfter.String(),
		Currency:     currencyIDR,
		CreatedAt:    t.CreatedAt,
	}
}

// transfer menangani POST /api/v1/wallet/transfer: memindahkan saldo pemilik access token ke
// wallet user lain. Dipasang di belakang middleware Idempotency, yang memberi reference_id.
//
//	@Summary		Transfer to another wallet
//	@Description	Moves balance from the caller's wallet to another user's wallet in one database transaction.
//	@Description	The sender is always the access token owner. Amounts are decimal strings, e.g. "50000.00".
//	@Description	A missing or disabled recipient both return RECIPIENT_NOT_FOUND, and the recipient's balance is never returned.
//	@Description	A retry with the same Idempotency-Key and body replays the stored 201 or 422 response instead of transferring again.
//	@Tags			wallet
//	@Accept			json
//	@Produce		json
//	@Security		BearerAuth
//	@Param			Idempotency-Key	header		string			true	"Unique per transfer intent, e.g. a UUID; reuse it only to retry the same request"
//	@Param			request			body		transferRequest	true	"Recipient wallet and amount"
//	@Success		201				{object}	transferResponse
//	@Header			201				{string}	Idempotent-Replayed	"true when the response is replayed from an earlier request"
//	@Failure		400				{object}	apierror.Response	"INVALID_REQUEST, VALIDATION_ERROR, IDEMPOTENCY_KEY_REQUIRED or INVALID_IDEMPOTENCY_KEY"
//	@Failure		401				{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403				{object}	apierror.Response	"FORBIDDEN (not a user account) or ACCOUNT_DISABLED"
//	@Failure		404				{object}	apierror.Response	"RECIPIENT_NOT_FOUND"
//	@Failure		409				{object}	apierror.Response	"IDEMPOTENCY_IN_PROGRESS"
//	@Header			409				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		413				{object}	apierror.Response	"PAYLOAD_TOO_LARGE"
//	@Failure		422				{object}	apierror.Response	"INSUFFICIENT_BALANCE, SELF_TRANSFER, BALANCE_LIMIT_EXCEEDED or IDEMPOTENCY_KEY_REUSED"
//	@Failure		429				{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500				{object}	apierror.Response	"INTERNAL_ERROR"
//	@Failure		503				{object}	apierror.Response	"SERVICE_UNAVAILABLE (idempotency store is down)"
//	@Header			503				{integer}	Retry-After			"Seconds to wait before retrying"
//	@Router			/wallet/transfer [post]
func (h *walletHandler) transfer(c *gin.Context) {
	ctx := c.Request.Context()
	claims, hasClaims := middleware.ClaimsFrom(c)
	referenceID, hasReference := middleware.ReferenceIDFrom(c)
	if !hasClaims || !hasReference {
		// Bug penyusunan route, bukan kesalahan client: Auth atau Idempotency belum dipasang.
		logger.FromContext(ctx).Error("transfer used without Auth or Idempotency")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	var req transferRequest
	if !bindJSON(c, &req) {
		return
	}

	result, err := h.wallets.Transfer(ctx, wallet.TransferInput{
		SenderUserID:      claims.UserID,
		RecipientWalletID: req.ToWalletID,
		Amount:            req.Amount,
		ReferenceID:       referenceID,
	})
	if err != nil {
		writeTransferError(c, err)
		return
	}

	// Struk transfer memuat saldo: jangan disimpan di cache browser.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, newTransferResponse(result))
}

// writeTransferError memetakan error usecase transfer ke response. Status 422 berarti aturan
// bisnis menolak, dan middleware Idempotency menyimpannya: retry dengan key yang sama menerima
// 422 yang sama. 404 tidak disimpan, jadi client boleh mencoba lagi dengan key yang sama.
func writeTransferError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidMoney):
		writeError(c, http.StatusBadRequest, codeValidationError, messageInvalidMoney)
	case errors.Is(err, domain.ErrInvalidAmount):
		writeError(c, http.StatusBadRequest, codeValidationError, "Nominal transfer harus lebih dari nol")
	case errors.Is(err, domain.ErrRecipientNotFound):
		// Tidak ada dan nonaktif sengaja satu jawaban: pengirim tidak boleh tahu status akun orang lain.
		writeError(c, http.StatusNotFound, codeRecipientNotFound, "Wallet tujuan tidak ditemukan")
	case errors.Is(err, domain.ErrSelfTransfer):
		writeError(c, http.StatusUnprocessableEntity, codeSelfTransfer, "Tidak bisa transfer ke wallet sendiri")
	case errors.Is(err, domain.ErrInsufficientBalance):
		writeError(c, http.StatusUnprocessableEntity, codeInsufficientBalance, "Saldo tidak mencukupi")
	case errors.Is(err, domain.ErrBalanceLimitExceeded):
		writeError(c, http.StatusUnprocessableEntity, codeBalanceLimit, "Transfer melebihi batas saldo wallet tujuan")
	case errors.Is(err, domain.ErrReferenceReused):
		// Backstop database saat catatan Redis hilang: jawabannya sama dengan middleware Idempotency.
		writeError(c, http.StatusUnprocessableEntity, codeIdempotencyReused, messageIdempotencyUsed)
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	case errors.Is(err, domain.ErrWalletNotFound):
		// Sama dengan GET /wallet: setiap user punya wallet, jadi akunnya sudah tidak ada.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
	default:
		logger.FromContext(c.Request.Context()).Error("transfer failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
