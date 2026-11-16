// Package apierror menulis format error tunggal API. Dipakai handler dan middleware,
// supaya semua error terlihat sama di mata client dari mana pun asalnya.
package apierror

import "github.com/gin-gonic/gin"

// Kode error yang ditulis lebih dari satu package. Kode milik satu handler saja
// tetap tinggal di package handler.
const (
	CodeUnauthorized    = "UNAUTHORIZED"
	CodeForbidden       = "FORBIDDEN"
	CodePayloadTooLarge = "PAYLOAD_TOO_LARGE"
	CodeRateLimited     = "RATE_LIMITED"
	CodeInternalError   = "INTERNAL_ERROR"
)

// MessagePayloadTooLarge dipakai middleware BodyLimit dan handler yang membaca body.
const MessagePayloadTooLarge = "Body request terlalu besar"

// MessageInternalError sengaja umum: detail error hanya masuk log, tidak ke client.
const MessageInternalError = "Terjadi kesalahan pada server"

type detail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type response struct {
	Error detail `json:"error"`
}

// Abort menghentikan chain handler dan menulis
// {"error":{"code":"...","message":"..."}}.
func Abort(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, response{Error: detail{Code: code, Message: message}})
}
