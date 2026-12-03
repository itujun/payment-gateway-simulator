package httphandler

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/admin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/ledgerfilter"
)

// Jenis pemilik baris ledger di daftar admin.
const (
	ownerKindWallet   = "wallet"
	ownerKindMerchant = "merchant"
)

// ledgerOwnerResponse adalah pemilik satu baris ledger. id adalah ID wallet atau merchant (bukan ID
// akun), sama dengan nilai wallet_id/merchant_id di filter; email milik akun pemiliknya.
type ledgerOwnerResponse struct {
	Kind  string    `json:"kind" enums:"wallet,merchant"`
	ID    uuid.UUID `json:"id" swaggertype:"string" format:"uuid"`
	Email string    `json:"email" example:"budi@example.com"`
} //	@name	AdminLedgerOwner

// adminTransactionResponse adalah satu baris ledger di daftar admin: bentuk riwayat wallet, ditambah
// pemilik dan invoice terkait.
type adminTransactionResponse struct {
	ID           uuid.UUID `json:"id" swaggertype:"string" format:"uuid"`
	Type         string    `json:"type" enums:"topup,topup_simulated,transfer_in,transfer_out,payment_in,payment_out,refund_in,refund_out" example:"payment_in"`
	Direction    string    `json:"direction" enums:"credit,debit" example:"credit"`
	Amount       string    `json:"amount" example:"50000.00"`
	BalanceAfter string    `json:"balance_after" example:"125000.00"`
	Currency     string    `json:"currency" example:"IDR" enums:"IDR"`
	ReferenceID  uuid.UUID `json:"reference_id" swaggertype:"string" format:"uuid"`
	// PaymentID adalah invoice yang dibayar atau di-refund; null untuk top-up dan transfer.
	PaymentID *uuid.UUID          `json:"payment_id" swaggertype:"string" format:"uuid" extensions:"x-nullable"`
	Owner     ledgerOwnerResponse `json:"owner"`
	CreatedAt time.Time           `json:"created_at" format:"date-time"`
} //	@name	AdminTransaction

// adminTransactionPageResponse adalah satu halaman daftar transaksi admin, terbaru lebih dulu.
type adminTransactionPageResponse struct {
	// Data selalu array, juga saat kosong, supaya client tidak perlu memeriksa null.
	Data []adminTransactionResponse `json:"data"`
	// NextCursor null berarti halaman terakhir. Selain itu kirim sebagai query cursor untuk halaman berikutnya.
	NextCursor *string `json:"next_cursor" extensions:"x-nullable" example:"MjAyNi0xMi0wM1QwMzowMDowMC41Wl8wMTlhY2IyZC0yZjQ3LTdlODgtOTM4Mi03ZTZmNWE0YjMzYjM"`
} //	@name	AdminTransactionPage

func newAdminTransactionPageResponse(page admin.TransactionPage) adminTransactionPageResponse {
	data := make([]adminTransactionResponse, len(page.Transactions))
	for i, t := range page.Transactions {
		owner := ledgerOwnerResponse{Email: t.OwnerEmail}
		// Tepat satu pemilik per baris (chk_exactly_one_owner).
		if t.WalletID != nil {
			owner.Kind, owner.ID = ownerKindWallet, *t.WalletID
		} else if t.MerchantID != nil {
			owner.Kind, owner.ID = ownerKindMerchant, *t.MerchantID
		}
		data[i] = adminTransactionResponse{
			ID:           t.ID,
			Type:         string(t.Type),
			Direction:    transactionDirection(t.Type),
			Amount:       t.Amount.String(),
			BalanceAfter: t.BalanceAfter.String(),
			Currency:     currencyIDR,
			ReferenceID:  t.ReferenceID,
			PaymentID:    t.PaymentRequestID,
			Owner:        owner,
			CreatedAt:    t.CreatedAt,
		}
	}
	res := adminTransactionPageResponse{Data: data}
	if page.NextCursor != "" {
		res.NextCursor = &page.NextCursor
	}
	return res
}

// listTransactions menangani GET /api/v1/admin/transactions: ledger seluruh platform, satu halaman
// per request.
//
//	@Summary		List all transactions (admin)
//	@Description	Returns ledger entries of every wallet and merchant, newest first, one page at a time, with the owner of each entry.
//	@Description	wallet_id and merchant_id narrow the list to one owner (IDs from GET /admin/users); send at most one. An unknown ID returns an empty page.
//	@Description	To get the next page, send next_cursor from the previous page as cursor (keep the same filters). URL-encode from and to: a "+" in a time zone must be sent as %2B.
//	@Tags			admin
//	@Produce		json
//	@Security		BearerAuth
//	@Param			type		query		[]string	false	"Filter by type; repeat to match any of several"	collectionFormat(multi)	Enums(topup, topup_simulated, transfer_in, transfer_out, payment_in, payment_out, refund_in, refund_out)
//	@Param			wallet_id	query		string		false	"Only entries of this wallet"						format(uuid)
//	@Param			merchant_id	query		string		false	"Only entries of this merchant"						format(uuid)
//	@Param			from		query		string		false	"Inclusive lower bound, RFC3339 with time zone"		format(date-time)
//	@Param			to			query		string		false	"Exclusive upper bound, RFC3339 with time zone"		format(date-time)
//	@Param			limit		query		integer		false	"Entries per page"									minimum(1)	maximum(100)	default(20)
//	@Param			cursor		query		string		false	"next_cursor from the previous page; omit for the first page"
//	@Success		200			{object}	adminTransactionPageResponse
//	@Failure		400			{object}	apierror.Response	"VALIDATION_ERROR"
//	@Failure		401			{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403			{object}	apierror.Response	"FORBIDDEN (not an admin account) or ACCOUNT_DISABLED"
//	@Failure		429			{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429			{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500			{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/admin/transactions [get]
func (h *adminHandler) listTransactions(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("admin transactions used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	page, err := h.admin.ListTransactions(ctx, admin.ListTransactionsInput{
		AdminUserID: claims.UserID,
		WalletID:    c.Query("wallet_id"),
		MerchantID:  c.Query("merchant_id"),
		Input: ledgerfilter.Input{
			Types:  c.QueryArray("type"),
			From:   c.Query("from"),
			To:     c.Query("to"),
			Limit:  c.Query("limit"),
			Cursor: c.Query("cursor"),
		},
	})
	if err != nil {
		writeAdminTransactionsError(c, err)
		return
	}

	// Daftar memuat saldo dan email: jangan disimpan di cache browser.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newAdminTransactionPageResponse(page))
}

// writeAdminTransactionsError memetakan error daftar transaksi admin. Filter ledger memakai pesan
// yang sama dengan riwayat wallet; sisanya sama dengan route admin lain.
func writeAdminTransactionsError(c *gin.Context, err error) {
	if writeLedgerFilterError(c, err) {
		return
	}
	switch {
	case errors.Is(err, admin.ErrInvalidOwnerID):
		writeError(c, http.StatusBadRequest, codeValidationError, "wallet_id dan merchant_id harus UUID")
	case errors.Is(err, admin.ErrConflictingOwnerFilter):
		writeError(c, http.StatusBadRequest, codeValidationError, "Kirim salah satu saja: wallet_id atau merchant_id")
	default:
		writeAdminError(c, err, "list admin transactions failed")
	}
}
