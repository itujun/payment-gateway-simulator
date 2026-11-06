package middleware

import (
	"regexp"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	// RequestIDHeader membawa request ID pada request dan response.
	RequestIDHeader = "X-Request-ID"

	requestIDKey = "request_id"
)

// Nilai dari client masuk ke log, jadi bentuknya dibatasi
// supaya client tidak bisa menyisipkan baris log palsu.
var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// RequestID memberi setiap request satu ID. ID dari client dipakai bila
// formatnya valid, supaya satu request bisa ditelusuri lintas sistem.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(RequestIDHeader)
		if !validRequestID.MatchString(id) {
			id = uuid.NewString()
		}
		c.Set(requestIDKey, id)
		c.Header(RequestIDHeader, id)
		c.Next()
	}
}
