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
	return bindResult(c, c.ShouldBindJSON(dst))
}

// bindOptionalJSON sama dengan bindJSON, tetapi body kosong diterima dan dst tetap bernilai nol.
// Untuk route yang semua field body-nya opsional (mis. refund dengan alasan opsional), supaya
// client boleh mengirim POST tanpa body.
func bindOptionalJSON(c *gin.Context, dst any) bool {
	err := c.ShouldBindJSON(dst)
	// Decoder JSON menjawab io.EOF bila body kosong (atau hanya spasi), bukan bila JSON terpotong.
	if errors.Is(err, io.EOF) {
		return true
	}
	return bindResult(c, err)
}

// bindResult menulis response error untuk hasil bind yang gagal. Hasilnya true bila err nil.
func bindResult(c *gin.Context, err error) bool {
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
