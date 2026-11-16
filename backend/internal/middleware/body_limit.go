package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
)

// BodyLimit membatasi ukuran body request, supaya client tidak bisa menghabiskan memori
// server dengan body raksasa. Body yang mengaku terlalu besar lewat Content-Length langsung
// ditolak 413. Body tanpa Content-Length (chunked) atau yang berbohong dipotong
// http.MaxBytesReader: pembacaan berhenti dengan *http.MaxBytesError di handler.
func BodyLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.ContentLength > maxBytes {
			apierror.Abort(c, http.StatusRequestEntityTooLarge, apierror.CodePayloadTooLarge, apierror.MessagePayloadTooLarge)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}
