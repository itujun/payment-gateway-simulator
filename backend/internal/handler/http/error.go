package httphandler

import (
	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
)

// Kode error handler. Kode yang juga ditulis middleware ada di package apierror.
const (
	codeInvalidRequest      = apierror.CodeInvalidRequest
	codeValidationError     = "VALIDATION_ERROR"
	codeNotFound            = "NOT_FOUND"
	codeMethodNotAllowed    = "METHOD_NOT_ALLOWED"
	codeEmailAlreadyExists  = "EMAIL_ALREADY_EXISTS"
	codeInvalidCredentials  = "INVALID_CREDENTIALS" //nolint:gosec // G101 alarm palsu: kode error, bukan kredensial
	codeAccountDisabled     = apierror.CodeAccountDisabled
	codeInvalidRefreshToken = "INVALID_REFRESH_TOKEN"
	codeRecipientNotFound   = "RECIPIENT_NOT_FOUND"
	codeSelfTransfer        = "SELF_TRANSFER"
	codeInsufficientBalance = "INSUFFICIENT_BALANCE"
	codeBalanceLimit        = "BALANCE_LIMIT_EXCEEDED"
	codePaymentGateway      = "PAYMENT_GATEWAY_ERROR"
	codeInvalidSignature    = "INVALID_SIGNATURE"
	codeTopupNotFound       = "TOPUP_NOT_FOUND"
	codeCallbackURLRequired = "CALLBACK_URL_REQUIRED"
	codePaymentNotFound     = "PAYMENT_NOT_FOUND"
	codePaymentAlreadyPaid  = "PAYMENT_ALREADY_PAID"
	codePaymentExpired      = "PAYMENT_EXPIRED"
	codeMerchantInactive    = "MERCHANT_INACTIVE"
	codePaymentRefunded     = "PAYMENT_ALREADY_REFUNDED"
	codeNotRefundable       = "PAYMENT_NOT_REFUNDABLE"
	codeUserNotFound        = "USER_NOT_FOUND"
	codeAdminProtected      = "ADMIN_ACCOUNT_PROTECTED"
	codeWebhookNotFound     = "WEBHOOK_NOT_FOUND"
	codeWebhookNotRetryable = "WEBHOOK_NOT_RETRYABLE"
	codeIdempotencyReused   = apierror.CodeIdempotencyKeyReused
	codeUnauthorized        = apierror.CodeUnauthorized
	codePayloadTooLarge     = apierror.CodePayloadTooLarge
	codeInternalError       = apierror.CodeInternalError
	codeServiceUnavailable  = apierror.CodeServiceUnavailable
)

const (
	messageInternalError   = apierror.MessageInternalError
	messagePayloadTooLarge = apierror.MessagePayloadTooLarge
	messageIdempotencyUsed = apierror.MessageIdempotencyKeyReused
)

// messageSessionInvalid dipakai route ber-login saat akun pemilik token sudah tidak ada:
// token masih sah, tapi sesinya tidak berguna lagi, jadi client harus login ulang.
const messageSessionInvalid = "Sesi tidak valid, silakan login ulang"

// messageInvalidMoney dipakai setiap route yang menerima nominal uang (transfer, top-up).
const messageInvalidMoney = `Nominal harus angka rupiah tanpa tanda dan pemisah ribuan, maksimal dua desimal, mis. "50000.00"`

// messageInvalidTopupAmount dipakai top-up simulasi dan top-up Midtrans, yang aturan nominalnya sama.
const messageInvalidTopupAmount = "Nominal top-up harus rupiah utuh antara Rp10.000 dan Rp10.000.000"

// messagePaymentNotFound dipakai route yang membaca invoice lewat ID di path (halaman bayar,
// checkout T2.4, refund T2.10).
const messagePaymentNotFound = "Payment request tidak ditemukan"

// messageSessionExpired sengaja sama untuk cookie kosong, token tidak dikenal, kedaluwarsa,
// dan token yang dipakai ulang: client cukup tahu harus login ulang.
const messageSessionExpired = "Sesi tidak valid atau sudah berakhir, silakan login ulang"

// writeError menghentikan chain handler dan menulis format error tunggal API.
// Formatnya ada di package apierror supaya middleware memakai format yang sama.
func writeError(c *gin.Context, status int, code, message string) {
	apierror.Abort(c, status, code, message)
}
