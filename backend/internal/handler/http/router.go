package httphandler

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

const apiPrefix = "/api/v1"

// NewRouter merangkai engine Gin beserta seluruh route API.
func NewRouter(readinessChecks []ReadinessCheck) (*gin.Engine, error) {
	router := gin.New()
	router.HandleMethodNotAllowed = true

	// Tidak ada proxy yang dipercaya sampai TRUSTED_PROXIES tersedia,
	// jadi client tidak bisa memalsukan IP lewat header X-Forwarded-For.
	if err := router.SetTrustedProxies(nil); err != nil {
		return nil, fmt.Errorf("set trusted proxies: %w", err)
	}

	router.Use(gin.CustomRecovery(handlePanic))
	router.NoRoute(handleNotFound)
	router.NoMethod(handleMethodNotAllowed)

	api := router.Group(apiPrefix)
	api.GET("/health", health)
	api.GET("/ready", ready(readinessChecks))

	return router, nil
}

func handlePanic(c *gin.Context, _ any) {
	writeError(c, http.StatusInternalServerError, codeInternalError, "Terjadi kesalahan pada server")
}

func handleNotFound(c *gin.Context) {
	writeError(c, http.StatusNotFound, codeNotFound, "Resource tidak ditemukan")
}

func handleMethodNotAllowed(c *gin.Context) {
	writeError(c, http.StatusMethodNotAllowed, codeMethodNotAllowed, "Method tidak diizinkan")
}
