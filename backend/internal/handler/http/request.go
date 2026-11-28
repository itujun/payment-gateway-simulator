package httphandler

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// bindJSON membaca body JSON ke dst. Bila gagal, response error sudah ditulis dan hasilnya false,
// jadi handler cukup return. Validasi isi field tetap di usecase.
func bindJSON(c *gin.Context, dst any) bool {
	err := c.ShouldBindJSON(dst)
	if err == nil {
		return true
	}
	// Body dipotong middleware.BodyLimit di tengah jalan: bukan JSON rusak, tapi terlalu besar.
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(c, http.StatusRequestEntityTooLarge, codePayloadTooLarge, messagePayloadTooLarge)
		return false
	}
	writeError(c, http.StatusBadRequest, codeInvalidRequest, "Body request harus berupa JSON yang valid")
	return false
}

// readBody membaca body mentah, untuk handler yang butuh byte aslinya (mis. verifikasi signature).
// Bila gagal, response error sudah ditulis dan hasilnya false.
func readBody(c *gin.Context) ([]byte, bool) {
	body, err := io.ReadAll(c.Request.Body)
	if err == nil {
		return body, true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(c, http.StatusRequestEntityTooLarge, codePayloadTooLarge, messagePayloadTooLarge)
		return nil, false
	}
	writeError(c, http.StatusBadRequest, codeInvalidRequest, "Body request tidak bisa dibaca")
	return nil, false
}
