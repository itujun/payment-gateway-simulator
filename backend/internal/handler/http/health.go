package httphandler

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	readinessTimeout  = 2 * time.Second
	retryAfterSeconds = "5"
)

// ReadinessCheck adalah satu dependency yang harus hidup agar API siap melayani request.
type ReadinessCheck struct {
	Name string
	Ping func(ctx context.Context) error
}

type healthResponse struct {
	Status string `json:"status"`
}

// health menjawab apakah proses API hidup, tanpa memeriksa dependency.
func health(c *gin.Context) {
	c.JSON(http.StatusOK, healthResponse{Status: "OK"})
}

// ready menjawab apakah API siap melayani request. Nama dependency yang gagal
// hanya masuk log, supaya detail infrastruktur tidak terlihat oleh client.
func ready(checks []ReadinessCheck) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), readinessTimeout)
		defer cancel()

		for _, check := range checks {
			if err := check.Ping(ctx); err != nil {
				log.Printf("readiness check %s failed: %v", check.Name, err)
				c.Header("Retry-After", retryAfterSeconds)
				writeError(c, http.StatusServiceUnavailable, codeServiceUnavailable, "Layanan belum siap")
				return
			}
		}
		c.JSON(http.StatusOK, healthResponse{Status: "OK"})
	}
}
