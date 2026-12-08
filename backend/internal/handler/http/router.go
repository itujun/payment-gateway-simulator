package httphandler

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
	"go.uber.org/zap"
)

const apiPrefix = "/api/v1"

// maxBodyBytes membatasi body setiap request. 1 MiB jauh di atas body JSON terbesar API ini
// (beberapa KB), tapi cukup kecil supaya body raksasa tidak menghabiskan memori server.
const maxBodyBytes = 1 << 20

// endpointWallet* adalah nama endpoint di key idempotency. Nama ini ikut membentuk
// reference_id yang tersimpan di ledger, jadi jangan diganti setelah dipakai: retry dengan key
// lama tidak akan dikenali lagi, baik di Redis maupun di database.
const (
	endpointWalletTransfer       = "wallet-transfer"
	endpointWalletTopupSimulated = "wallet-topup-simulated"
)

// endpointPaymentCreate dipakai kedua pintu create payment request (API key dan dashboard), supaya
// retry lewat pintu mana pun dengan key yang sama memutar ulang response yang sama.
const endpointPaymentCreate = "payment-create"

// endpointPaymentCheckout adalah nama endpoint idempotency bayar invoice. Seperti endpoint lain,
// ikut membentuk reference_id di ledger, jadi tidak boleh diganti setelah dipakai.
const endpointPaymentCheckout = "payment-checkout"

// endpointRefundCreate dipakai kedua pintu refund (API key dan dashboard), seperti create payment.
// Ikut membentuk reference_id refund, jadi tidak boleh diganti setelah dipakai.
const endpointRefundCreate = "refund-create"

// Dependencies adalah semua yang dibutuhkan route API, dirangkai di main.
type Dependencies struct {
	ReadinessChecks []ReadinessCheck
	Auth            AuthService
	Wallet          WalletService
	Merchant        MerchantService
	Payment         PaymentService
	Refund          RefundService
	Admin           AdminService
	// AccessTokens memeriksa access token di route yang wajib login. Di production diisi *token.Manager.
	AccessTokens middleware.AccessTokenParser
	// APIKeys mencari merchant pemilik API key di route Payment API. Di production diisi
	// *postgres.MerchantRepository.
	APIKeys middleware.MerchantByAPIKey
	// RateLimiter menghitung jatah request setiap route. Wajib diisi; di production *ratelimit.Limiter.
	RateLimiter middleware.Limiter
	// Idempotency mencatat hasil route yang memindahkan uang. Wajib diisi; di production
	// *idempotency.Store.
	Idempotency middleware.IdempotencyStore
	// TrustedProxies adalah IP atau CIDR reverse proxy yang boleh mengisi X-Forwarded-For.
	// Kosong berarti IP klien selalu diambil dari koneksi, jadi tidak bisa dipalsukan lewat header.
	TrustedProxies []string
	// SecureCookies menambah atribut Secure pada cookie, supaya hanya dikirim lewat HTTPS.
	// Dimatikan di development karena server lokal memakai HTTP biasa.
	SecureCookies bool
	// PublicAppURL adalah origin frontend untuk checkout_url invoice; kosong berarti checkout_url null.
	PublicAppURL string
	// EnableAPIDocs memasang Swagger UI di /api/docs/. Mati secara default, supaya peta seluruh
	// API tidak terbuka di production kecuali memang dipilih.
	EnableAPIDocs bool
	// EnableSimulatedTopup memasang POST /api/v1/wallet/topup/simulated, jalur cadangan demo
	// yang menambah saldo tanpa pembayaran. Mati berarti route tidak ada sama sekali (404).
	EnableSimulatedTopup bool
	// Topup membuat top-up lewat Midtrans dan memproses notifikasinya. nil berarti top-up Midtrans
	// mati (MIDTRANS_SERVER_KEY kosong di development): POST /api/v1/wallet/topup dan
	// POST /api/v1/webhooks/midtrans tidak dipasang (404).
	Topup TopupService
}

// NewRouter merangkai engine Gin beserta seluruh route API.
func NewRouter(log *zap.Logger, deps Dependencies) (*gin.Engine, error) {
	// Tanpa limiter, route rate limit akan panic saat dipanggil. Ditolak sejak awal (fail fast).
	if deps.RateLimiter == nil {
		return nil, errors.New("rate limiter is required")
	}
	// Tanpa store, route transfer akan panic saat dipanggil, dan uang tidak boleh dipindah
	// tanpa perlindungan request ganda. Ditolak sejak awal juga.
	if deps.Idempotency == nil {
		return nil, errors.New("idempotency store is required")
	}
	limit := func(rule ratelimit.Rule, subject middleware.Subject) gin.HandlerFunc {
		return middleware.RateLimit(deps.RateLimiter, rule, subject)
	}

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

	if deps.EnableAPIDocs {
		router.GET(apiDocsPath+"/*any", apiDocs())
	}

	// Satu sumber untuk dua hal: route opsional dipasang (di bawah) dan GET /config melaporkannya.
	features := featuresResponse{
		SimulatedTopup: deps.EnableSimulatedTopup,
		MidtransTopup:  deps.Topup != nil,
	}

	api := router.Group(apiPrefix)
	api.GET("/health", health)
	api.GET("/ready", ready(deps.ReadinessChecks))
	api.GET("/config", appConfig(features))

	authHandler := &authHandler{auth: deps.Auth, secureCookies: deps.SecureCookies}
	authRoutes := api.Group("/auth")
	authRoutes.POST("/register", limit(ruleRegisterIP, middleware.ByClientIP), authHandler.register)
	authRoutes.POST("/register/merchant", limit(ruleRegisterIP, middleware.ByClientIP), authHandler.registerMerchant)
	// IP dulu: request dari IP yang sudah diblokir tidak perlu membaca body untuk email.
	authRoutes.POST("/login",
		limit(ruleLoginIP, middleware.ByClientIP),
		limit(ruleLoginEmail, middleware.ByEmail),
		authHandler.login)
	authRoutes.POST("/refresh", limit(ruleRefreshIP, middleware.ByClientIP), authHandler.refresh)
	// Logout tidak memakai Auth: cukup cookie refresh token, supaya user yang access token-nya
	// sudah habis tetap bisa logout.
	authRoutes.POST("/logout", limit(ruleLogoutIP, middleware.ByClientIP), authHandler.logout)

	// Semua route di grup ini wajib login. Route khusus role tertentu dipasang di sub-grup
	// dengan middleware.RequireRole, seperti /wallet di bawah.
	// Setiap route baru wajib dicatat di routePolicy (rbac_test.go), termasuk rate limit-nya,
	// dan dianotasi swag lalu make docs (api_docs_contract_test.go).
	// Rate limit dipasang per route setelah Auth dan RequireRole: request yang ditolak penjaga
	// tidak menghabiskan jatah, dan ByUser butuh identitas dari Auth.
	protected := api.Group("", middleware.Auth(deps.AccessTokens))
	protected.GET("/me", limit(ruleUserRead, middleware.ByUser), authHandler.me)

	// Hanya role user yang punya wallet; saldo merchant ada di dashboard merchant (Fase 2).
	walletHandler := &walletHandler{wallets: deps.Wallet}
	walletRoutes := protected.Group("/wallet", middleware.RequireRole(domain.RoleUser))
	walletRoutes.GET("", limit(ruleUserRead, middleware.ByUser), walletHandler.get)
	walletRoutes.GET("/transactions", limit(ruleUserRead, middleware.ByUser), walletHandler.listTransactions)
	// Idempotency setelah rate limit: request yang jatahnya habis tidak membuat catatan di Redis.
	walletRoutes.POST("/transfer",
		limit(ruleTransferUser, middleware.ByUser),
		middleware.Idempotency(deps.Idempotency, endpointWalletTransfer, middleware.ByUser),
		walletHandler.transfer)
	if features.SimulatedTopup {
		walletRoutes.POST("/topup/simulated",
			limit(ruleTopupSimulatedUser, middleware.ByUser),
			middleware.Idempotency(deps.Idempotency, endpointWalletTopupSimulated, middleware.ByUser),
			walletHandler.topupSimulated)
	}
	// Tanpa Idempotency: top-up ini tidak memindahkan saldo, jadi retry paling buruk hanya membuat
	// top-up pending baru. Rate limit yang menahan penumpukannya.
	if features.MidtransTopup {
		topupHandler := &topupHandler{topups: deps.Topup}
		walletRoutes.POST("/topup", limit(ruleTopupUser, middleware.ByUser), topupHandler.create)
		walletRoutes.GET("/topups/:id", limit(ruleUserRead, middleware.ByUser), topupHandler.get)
		// Dipanggil server Midtrans: tanpa Auth (keaslian dari signature) dan tanpa rate limit
		// (IP Midtrans berganti-ganti, dan retry-nya tidak boleh ditolak 429).
		api.POST("/webhooks/midtrans", topupHandler.notification)
	}

	// Hanya role merchant yang punya profil merchant. Rotasi lewat JWT dashboard, bukan API key:
	// key yang hilang atau bocor tetap bisa diganti. Tanpa Idempotency: rotasi tidak memindahkan
	// uang, dan retry paling buruk membuat key lain (key terakhir yang berlaku).
	merchantHandler := &merchantHandler{merchants: deps.Merchant}
	merchantRoutes := protected.Group("/merchant", middleware.RequireRole(domain.RoleMerchant))
	merchantRoutes.POST("/api-key/rotate", limit(ruleAPIKeyRotateUser, middleware.ByUser), merchantHandler.rotateAPIKey)
	merchantRoutes.GET("/profile", limit(ruleUserRead, middleware.ByUser), merchantHandler.profile)
	// Tanpa Idempotency: tidak memindahkan uang, dan mengirim URL yang sama dua kali hasilnya sama.
	merchantRoutes.PATCH("/callback-url", limit(ruleMerchantSettingsUser, middleware.ByUser), merchantHandler.updateCallbackURL)
	// Secret jarang dibaca (sekali saat memasang server merchant), jadi memakai jatah pengaturan yang
	// ketat, bukan user-read: access token curian tidak bisa dipakai membacanya berulang-ulang.
	merchantRoutes.GET("/webhook-secret", limit(ruleMerchantSettingsUser, middleware.ByUser), merchantHandler.webhookSecret)

	// Create payment request punya dua pintu ke satu handler: Payment API untuk server merchant
	// (API key) dan dashboard (JWT, karena API key tidak boleh ada di browser). APIKeyAuth memasang
	// identitas dengan bentuk yang sama dengan Auth, jadi rule rate limit dan endpoint Idempotency
	// yang sama membuat kedua pintu berbagi jatah dan catatan.
	paymentHandler := &paymentHandler{payments: deps.Payment, publicAppURL: deps.PublicAppURL}
	paymentCreateLimit := limit(rulePaymentCreateUser, middleware.ByUser)
	paymentCreateIdempotency := middleware.Idempotency(deps.Idempotency, endpointPaymentCreate, middleware.ByUser)
	merchantRoutes.POST("/payments", paymentCreateLimit, paymentCreateIdempotency, paymentHandler.createFromDashboard)
	merchantRoutes.GET("/payments", limit(ruleUserRead, middleware.ByUser), paymentHandler.listForMerchant)
	// Route Payment API dipasang di grup ini, bukan di protected: yang diterima API key, bukan JWT.
	// Tanpa RequireRole: APIKeyAuth selalu memasang role merchant.
	paymentAPI := api.Group("", middleware.APIKeyAuth(deps.APIKeys))
	paymentAPI.POST("/payments", paymentCreateLimit, paymentCreateIdempotency, paymentHandler.create)
	// Halaman bayar invoice untuk user (JWT). Path diawali /payments seperti Payment API, tetapi
	// grupnya protected: route ini menerima access token, bukan API key.
	checkoutRoutes := protected.Group("/payments", middleware.RequireRole(domain.RoleUser))
	checkoutRoutes.GET("/:id", limit(ruleUserRead, middleware.ByUser), paymentHandler.getCheckout)
	// Bayar invoice dengan saldo wallet. Tanpa body: invoice dari path, pembayar dari token. ID invoice
	// ikut sidik jari Idempotency, jadi key yang sama untuk invoice lain dijawab 422, bukan replay.
	checkoutRoutes.POST("/:id/pay",
		limit(ruleCheckoutUser, middleware.ByUser),
		middleware.Idempotency(deps.Idempotency, endpointPaymentCheckout, middleware.ByUser),
		paymentHandler.pay,
	)

	// Refund punya dua pintu seperti create payment, dengan rule rate limit dan endpoint Idempotency
	// bersama. ID invoice ikut sidik jari Idempotency, jadi key yang sama untuk invoice lain dijawab
	// 422, bukan replay.
	refundHandler := &refundHandler{refunds: deps.Refund}
	refundLimit := limit(ruleRefundCreateUser, middleware.ByUser)
	refundIdempotency := middleware.Idempotency(deps.Idempotency, endpointRefundCreate, middleware.ByUser)
	merchantRoutes.POST("/payments/:id/refund", refundLimit, refundIdempotency, refundHandler.createFromDashboard)
	paymentAPI.POST("/payments/:id/refund", refundLimit, refundIdempotency, refundHandler.create)
	// Riwayat refund hanya di dashboard (JWT), seperti daftar invoice: hanya membaca.
	merchantRoutes.GET("/refunds", limit(ruleUserRead, middleware.ByUser), refundHandler.listForMerchant)

	// Panel admin. Admin bukan superuser: route user dan merchant di atas tetap menolak role admin,
	// dan route di grup ini hanya untuk role admin.
	adminHandler := &adminHandler{admin: deps.Admin}
	adminRoutes := protected.Group("/admin", middleware.RequireRole(domain.RoleAdmin))
	adminRoutes.GET("/users", limit(ruleUserRead, middleware.ByUser), adminHandler.listAccounts)
	// Mengubah status akun bersifat idempoten (status yang sama dikirim ulang = hasil sama) dan tidak
	// memindahkan uang, jadi tanpa Idempotency-Key, seperti PATCH callback-url.
	adminRoutes.PATCH("/users/:id/status", limit(ruleAdminWriteUser, middleware.ByUser), adminHandler.setAccountStatus)
	adminRoutes.GET("/transactions", limit(ruleUserRead, middleware.ByUser), adminHandler.listTransactions)
	adminRoutes.GET("/webhooks", limit(ruleUserRead, middleware.ByUser), adminHandler.listWebhooks)
	// Kirim ulang hanya menjadwalkan event failed (failed → retrying) dan tidak memindahkan uang.
	// Mengulang request sesudah berhasil dijawab 409, jadi tanpa Idempotency-Key.
	adminRoutes.POST("/webhooks/:id/retry", limit(ruleAdminWriteUser, middleware.ByUser), adminHandler.retryWebhook)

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
