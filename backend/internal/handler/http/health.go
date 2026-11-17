package httphandler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"go.uber.org/zap"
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
	Status string `json:"status" example:"OK"`
} //	@name	HealthResponse

// health menjawab apakah proses API hidup, tanpa memeriksa dependency.
//
//	@Summary		Liveness probe
//	@Description	Reports that the API process is running. Does not check PostgreSQL or Redis.
//	@Tags			health
//	@Produce		json
//	@Success		200	{object}	healthResponse
//	@Router			/health [get]
func health(c *gin.Context) {
	c.JSON(http.StatusOK, healthResponse{Status: "OK"})
}

// ready menjawab apakah API siap melayani request. Nama dependency yang gagal
// hanya masuk log, supaya detail infrastruktur tidak terlihat oleh client.
//
//	@Summary		Readiness probe
//	@Description	Reports whether PostgreSQL and Redis are reachable. Which dependency failed is only logged.
//	@Tags			health
//	@Produce		json
//	@Success		200	{object}	healthResponse
//	@Failure		503	{object}	apierror.Response	"SERVICE_UNAVAILABLE"
//	@Header			503	{integer}	Retry-After			"Seconds to wait before retrying"
//	@Router			/ready [get]
func ready(checks []ReadinessCheck) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), readinessTimeout)
		defer cancel()

		for _, check := range checks {
			if err := check.Ping(ctx); err != nil {
				logger.FromContext(ctx).Error("readiness check failed",
					zap.String("check", check.Name),
					zap.Error(err))
				c.Header("Retry-After", retryAfterSeconds)
				writeError(c, http.StatusServiceUnavailable, codeServiceUnavailable, "Layanan belum siap")
				return
			}
		}
		c.JSON(http.StatusOK, healthResponse{Status: "OK"})
	}
}
