package httphandler

import "github.com/gin-gonic/gin"

// Kode error yang dipakai di seluruh API.
const (
	codeInvalidRequest      = "INVALID_REQUEST"
	codeValidationError     = "VALIDATION_ERROR"
	codeNotFound            = "NOT_FOUND"
	codeMethodNotAllowed    = "METHOD_NOT_ALLOWED"
	codeEmailAlreadyExists  = "EMAIL_ALREADY_EXISTS"
	codeInvalidCredentials  = "INVALID_CREDENTIALS" //nolint:gosec // G101 alarm palsu: kode error, bukan kredensial
	codeAccountDisabled     = "ACCOUNT_DISABLED"
	codeInvalidRefreshToken = "INVALID_REFRESH_TOKEN"
	codeInternalError       = "INTERNAL_ERROR"
	codeServiceUnavailable  = "SERVICE_UNAVAILABLE"
)

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type errorResponse struct {
	Error errorDetail `json:"error"`
}

const messageInternalError = "Terjadi kesalahan pada server"

// messageSessionExpired sengaja sama untuk cookie kosong, token tidak dikenal, kedaluwarsa,
// dan token yang dipakai ulang: client cukup tahu harus login ulang.
const messageSessionExpired = "Sesi tidak valid atau sudah berakhir, silakan login ulang"

// writeError menghentikan chain handler dan menulis format error tunggal API.
func writeError(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, errorResponse{Error: errorDetail{Code: code, Message: message}})
}
