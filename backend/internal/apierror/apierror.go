// Package apierror menulis format error tunggal API. Dipakai handler dan middleware,
// supaya semua error terlihat sama di mata client dari mana pun asalnya.
package apierror

import "github.com/gin-gonic/gin"

// Kode error yang ditulis lebih dari satu package. Kode milik satu handler saja
// tetap tinggal di package handler.
const (
	CodeInvalidRequest     = "INVALID_REQUEST"
	CodeUnauthorized       = "UNAUTHORIZED"
	CodeForbidden          = "FORBIDDEN"
	CodeAccountDisabled    = "ACCOUNT_DISABLED"
	CodePayloadTooLarge    = "PAYLOAD_TOO_LARGE"
	CodeRateLimited        = "RATE_LIMITED"
	CodeInternalError      = "INTERNAL_ERROR"
	CodeServiceUnavailable = "SERVICE_UNAVAILABLE"
)

// Kode error middleware Idempotency. Ditaruh di sini supaya dokumentasi dan test route
// di package handler memakai nilai yang sama.
const (
	CodeIdempotencyKeyRequired = "IDEMPOTENCY_KEY_REQUIRED"
	CodeInvalidIdempotencyKey  = "INVALID_IDEMPOTENCY_KEY"
	CodeIdempotencyKeyReused   = "IDEMPOTENCY_KEY_REUSED"
	CodeIdempotencyInProgress  = "IDEMPOTENCY_IN_PROGRESS"
)

// MessagePayloadTooLarge dipakai middleware BodyLimit dan handler yang membaca body.
const MessagePayloadTooLarge = "Body request terlalu besar"

// MessageIdempotencyKeyReused dipakai middleware Idempotency (catatan Redis) dan handler yang
// menerima penolakan yang sama dari database (backstop reference_id): client melihat satu pesan.
const MessageIdempotencyKeyReused = "Idempotency-Key sudah dipakai untuk request dengan isi berbeda"

// MessageInternalError sengaja umum: detail error hanya masuk log, tidak ke client.
const MessageInternalError = "Terjadi kesalahan pada server"

// Detail adalah isi error: kode untuk dibaca program, pesan untuk ditampilkan ke user.
type Detail struct {
	Code    string `json:"code" example:"VALIDATION_ERROR"`
	Message string `json:"message" example:"Format email tidak valid"`
} //	@name	ErrorDetail

// Response adalah format tunggal setiap error API. Di-export supaya dokumentasi API
// (swag) bisa menampilkannya.
type Response struct {
	Error Detail `json:"error"`
} //	@name	ErrorResponse

// Abort menghentikan chain handler dan menulis
// {"error":{"code":"...","message":"..."}}.
func Abort(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, Response{Error: Detail{Code: code, Message: message}})
}
