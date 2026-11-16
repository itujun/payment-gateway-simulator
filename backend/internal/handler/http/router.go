package httphandler

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"go.uber.org/zap"
)

const apiPrefix = "/api/v1"

// maxBodyBytes membatasi body setiap request. 1 MiB jauh di atas body JSON terbesar API ini
// (beberapa KB), tapi cukup kecil supaya body raksasa tidak menghabiskan memori server.
const maxBodyBytes = 1 << 20

// Dependencies adalah semua yang dibutuhkan route API, dirangkai di main.
type Dependencies struct {
	ReadinessChecks []ReadinessCheck
	Auth            AuthService
	// AccessTokens memeriksa access token di route yang wajib login. Di production diisi *token.Manager.
	AccessTokens middleware.AccessTokenParser
	// TrustedProxies adalah IP atau CIDR reverse proxy yang boleh mengisi X-Forwarded-For.
	// Kosong berarti IP klien selalu diambil dari koneksi, jadi tidak bisa dipalsukan lewat header.
	TrustedProxies []string
	// SecureCookies menambah atribut Secure pada cookie, supaya hanya dikirim lewat HTTPS.
	// Dimatikan di development karena server lokal memakai HTTP biasa.
	SecureCookies bool
}

// NewRouter merangkai engine Gin beserta seluruh route API.
func NewRouter(log *zap.Logger, deps Dependencies) (*gin.Engine, error) {
	router := gin.New()
	router.HandleMethodNotAllowed = true

	// c.ClientIP() hanya membaca X-Forwarded-For bila request datang dari proxy di daftar ini.
	// Daftar kosong (nil) berarti tidak ada proxy yang dipercaya.
	if err := router.SetTrustedProxies(deps.TrustedProxies); err != nil {
		return nil, fmt.Errorf("set trusted proxies: %w", err)
	}

	// Urutan penting: recovery di posisi terdalam, supaya panic tetap tercatat
	// lengkap dengan request ID dan status 500. Writer nil mematikan log bawaan
	// Gin, yang mencetak header request (hanya Authorization yang disamarkan).
	router.Use(
		middleware.RequestID(),
		middleware.RequestLogger(log),
		gin.CustomRecoveryWithWriter(nil, handlePanic),
		middleware.BodyLimit(maxBodyBytes),
	)
	router.NoRoute(handleNotFound)
	router.NoMethod(handleMethodNotAllowed)

	api := router.Group(apiPrefix)
	api.GET("/health", health)
	api.GET("/ready", ready(deps.ReadinessChecks))

	authHandler := &authHandler{auth: deps.Auth, secureCookies: deps.SecureCookies}
	authRoutes := api.Group("/auth")
	authRoutes.POST("/register", authHandler.register)
	authRoutes.POST("/register/merchant", authHandler.registerMerchant)
	authRoutes.POST("/login", authHandler.login)
	authRoutes.POST("/refresh", authHandler.refresh)

	// Semua route di grup ini wajib login. Route khusus role tertentu dipasang di sub-grup
	// dengan middleware.RequireRole, mis. protected.Group("/wallet", middleware.RequireRole(domain.RoleUser)).
	// Setiap route baru wajib dicatat di routePolicy (rbac_test.go).
	protected := api.Group("", middleware.Auth(deps.AccessTokens))
	protected.GET("/me", authHandler.me)

	return router, nil
}

func handlePanic(c *gin.Context, recovered any) {
	logger.FromContext(c.Request.Context()).Error("panic recovered",
		zap.Any("panic", recovered),
		zap.Stack("stack"))
	writeError(c, http.StatusInternalServerError, codeInternalError, messageInternalError)
}

func handleNotFound(c *gin.Context) {
	writeError(c, http.StatusNotFound, codeNotFound, "Resource tidak ditemukan")
}

func handleMethodNotAllowed(c *gin.Context) {
	writeError(c, http.StatusMethodNotAllowed, codeMethodNotAllowed, "Method tidak diizinkan")
}
