package httphandler

import (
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

// Arah pergerakan saldo di riwayat. Dihitung dari jenis (domain.TransactionType.IsCredit), supaya
// client tidak perlu tahu jenis mana yang menambah saldo.
const (
	directionCredit = "credit"
	directionDebit  = "debit"
)

// transactionResponse adalah satu baris riwayat yang dilihat client. Pemilik (wallet_id) sengaja
// tidak dikirim: riwayat selalu milik pemilik access token.
type transactionResponse struct {
	ID        uuid.UUID `json:"id" swaggertype:"string" format:"uuid"`
	Type      string    `json:"type" enums:"topup,topup_simulated,transfer_in,transfer_out,payment_in,payment_out,refund_in,refund_out" example:"transfer_out"`
	Direction string    `json:"direction" enums:"credit,debit" example:"debit"`
	Amount    string    `json:"amount" example:"50000.00"`
	// BalanceAfter adalah saldo wallet tepat setelah baris ini.
	BalanceAfter string `json:"balance_after" example:"100000.50"`
	Currency     string `json:"currency" example:"IDR" enums:"IDR"`
	// ReferenceID sama dengan reference_id di struk transfer atau top-up yang membuat baris ini.
	ReferenceID uuid.UUID `json:"reference_id" swaggertype:"string" format:"uuid"`
	CreatedAt   time.Time `json:"created_at" format:"date-time"`
} //	@name	Transaction

// transactionPageResponse adalah satu halaman riwayat, terbaru lebih dulu.
type transactionPageResponse struct {
	// Data selalu array, juga saat kosong, supaya client tidak perlu memeriksa null.
	Data []transactionResponse `json:"data"`
	// NextCursor null berarti halaman terakhir. Selain itu kirim sebagai query cursor untuk halaman berikutnya.
	NextCursor *string `json:"next_cursor" extensions:"x-nullable" example:"MjAyNi0xMS0yNlQwMzoxMjozMC40ODEyWl8wMTlhY2IyZC0yZjQ3LTdlODgtOTM4Mi03ZTZmNWE0YjMzYjM"`
} //	@name	TransactionPage

func newTransactionPageResponse(page wallet.TransactionPage) transactionPageResponse {
	data := make([]transactionResponse, len(page.Transactions))
	for i, t := range page.Transactions {
		data[i] = transactionResponse{
			ID:           t.ID,
			Type:         string(t.Type),
			Direction:    transactionDirection(t.Type),
			Amount:       t.Amount.String(),
			BalanceAfter: t.BalanceAfter.String(),
			Currency:     currencyIDR,
			ReferenceID:  t.ReferenceID,
			CreatedAt:    t.CreatedAt,
		}
	}
	res := transactionPageResponse{Data: data}
	if page.NextCursor != "" {
		res.NextCursor = &page.NextCursor
	}
	return res
}

// transactionDirection menerjemahkan jenis transaksi ke arah pergerakan saldo pemiliknya.
func transactionDirection(t domain.TransactionType) string {
	if t.IsCredit() {
		return directionCredit
	}
	return directionDebit
}

// listTransactions menangani GET /api/v1/wallet/transactions: riwayat ledger wallet milik pemilik
// access token, satu halaman per request. Semua filter dibaca dari query string apa adanya; aturan
// isinya ada di usecase.
//
//	@Summary		Wallet transaction history
//	@Description	Returns the caller's ledger entries, newest first, one page at a time.
//	@Description	To get the next page, send next_cursor from the previous page as cursor (keep the same filters). next_cursor is null on the last page.
//	@Description	Amounts are decimal strings; direction is credit when the entry added balance and debit when it removed balance.
//	@Description	URL-encode from and to: a "+" in a time zone must be sent as %2B, otherwise it arrives as a space and is rejected.
//	@Tags			wallet
//	@Produce		json
//	@Security		BearerAuth
//	@Param			type	query		[]string	false	"Filter by type; repeat to match any of several, e.g. type=transfer_in&type=transfer_out"	collectionFormat(multi)	Enums(topup, topup_simulated, transfer_in, transfer_out, payment_in, payment_out, refund_in, refund_out)
//	@Param			from	query		string		false	"Inclusive lower bound, RFC3339 with time zone, e.g. 2026-11-01T00:00:00+07:00"				format(date-time)
//	@Param			to		query		string		false	"Exclusive upper bound, RFC3339 with time zone, e.g. 2026-12-01T00:00:00+07:00"				format(date-time)
//	@Param			limit	query		integer		false	"Entries per page"																			minimum(1)	maximum(100)	default(20)
//	@Param			cursor	query		string		false	"next_cursor from the previous page; omit for the first page"
//	@Success		200		{object}	transactionPageResponse
//	@Failure		400		{object}	apierror.Response	"VALIDATION_ERROR"
//	@Failure		401		{object}	apierror.Response	"UNAUTHORIZED"
//	@Failure		403		{object}	apierror.Response	"FORBIDDEN (not a user account) or ACCOUNT_DISABLED"
//	@Failure		429		{object}	apierror.Response	"RATE_LIMITED"
//	@Header			429		{integer}	Retry-After			"Seconds to wait before retrying"
//	@Failure		500		{object}	apierror.Response	"INTERNAL_ERROR"
//	@Router			/wallet/transactions [get]
func (h *walletHandler) listTransactions(c *gin.Context) {
	ctx := c.Request.Context()
	claims, ok := middleware.ClaimsFrom(c)
	if !ok {
		// Bug penyusunan route, bukan kesalahan client: Auth belum dipasang.
		logger.FromContext(ctx).Error("transaction history used without Auth")
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	// Query lain (mis. user_id atau wallet_id) diabaikan: pemilik riwayat selalu dari access token.
	page, err := h.wallets.ListTransactions(ctx, wallet.ListTransactionsInput{
		UserID: claims.UserID,
		Types:  c.QueryArray("type"),
		From:   c.Query("from"),
		To:     c.Query("to"),
		Limit:  c.Query("limit"),
		Cursor: c.Query("cursor"),
	})
	if err != nil {
		writeHistoryError(c, err)
		return
	}

	// Riwayat memuat saldo: jangan disimpan di cache browser.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, newTransactionPageResponse(page))
}

// writeHistoryError memetakan error usecase riwayat ke response. Setiap filter yang salah punya
// pesan sendiri, supaya client tahu query mana yang harus diperbaiki.
func writeHistoryError(c *gin.Context, err error) {
	if writeLedgerFilterError(c, err) {
		return
	}
	switch {
	case errors.Is(err, domain.ErrUserInactive):
		writeError(c, http.StatusForbidden, codeAccountDisabled, "Akun dinonaktifkan")
	case errors.Is(err, domain.ErrWalletNotFound):
		// Sama dengan GET /wallet: setiap user punya wallet, jadi akunnya sudah tidak ada.
		writeError(c, http.StatusUnauthorized, codeUnauthorized, messageSessionInvalid)
	default:
		logger.FromContext(c.Request.Context()).Error("list transactions failed", zap.Error(err))
		writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}

// writeLedgerFilterError menulis 400 untuk filter daftar ledger yang tidak sah (aturan ledgerfilter:
// type, from/to, limit, cursor) dan mengembalikan true. Dipakai riwayat wallet dan daftar transaksi
// admin, supaya pesannya sama. Hasil false berarti err bukan error filter dan belum ada yang ditulis.
func writeLedgerFilterError(c *gin.Context, err error) bool {
	if writePageError(c, err) {
		return true
	}
	switch {
	case errors.Is(err, domain.ErrInvalidTransactionType):
		writeError(c, http.StatusBadRequest, codeValidationError,
			"type harus salah satu dari: topup, topup_simulated, transfer_in, transfer_out, payment_in, payment_out, refund_in, refund_out")
	case errors.Is(err, domain.ErrInvalidTimeRange):
		writeError(c, http.StatusBadRequest, codeValidationError,
			`from dan to harus timestamp RFC3339 dengan zona waktu, mis. "2026-11-01T00:00:00+07:00" (tanda + dikirim sebagai %2B), dan from harus sebelum to`)
	default:
		return false
	}
	return true
}

// writePageError menulis 400 untuk limit atau cursor yang tidak sah (aturan keyset) dan mengembalikan
// true. Dipakai semua daftar berhalaman, supaya pesannya sama. Hasil false berarti err bukan error
// halaman dan belum ada yang ditulis.
func writePageError(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, domain.ErrInvalidPageLimit):
		writeError(c, http.StatusBadRequest, codeValidationError, "limit harus bilangan bulat 1 sampai 100")
	case errors.Is(err, domain.ErrInvalidCursor):
		writeError(c, http.StatusBadRequest, codeValidationError, "cursor tidak valid, muat ulang dari halaman pertama")
	default:
		return false
	}
	return true
}
