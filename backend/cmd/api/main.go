// Command api adalah entry point PayWaySim: memuat config, merangkai dependency,
// lalu menjalankan HTTP server dan worker pool dalam satu proses.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/config"
	"github.com/itujun/payment-gateway-simulator/backend/internal/credential"
	"github.com/itujun/payment-gateway-simulator/backend/internal/external/midtrans"
	"github.com/itujun/payment-gateway-simulator/backend/internal/external/webhookhttp"
	httphandler "github.com/itujun/payment-gateway-simulator/backend/internal/handler/http"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/password"
	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/redis"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/admin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/merchant"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/payment"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/refund"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/webhook"
	"github.com/itujun/payment-gateway-simulator/backend/internal/worker"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

const (
	connectTimeout    = 5 * time.Second
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 60 * time.Second
	shutdownTimeout   = 15 * time.Second
)

func main() {
	// Dua kegagalan pertama memakai log standar: zap butuh config untuk dibuat.
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	appLogger, err := logger.New(cfg.IsProduction())
	if err != nil {
		log.Fatal(err)
	}

	if err := run(cfg, appLogger); err != nil {
		appLogger.Fatal("application stopped", zap.Error(err))
	}
}

func run(cfg *config.Config, appLogger *zap.Logger) error {
	// Error Sync diabaikan: stderr tidak mendukung sync di banyak sistem.
	defer func() { _ = appLogger.Sync() }()

	if cfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}

	// ctx selesai saat proses menerima SIGINT (Ctrl+C) atau SIGTERM (docker stop).
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	connectCtx, cancelConnect := context.WithTimeout(ctx, connectTimeout)
	defer cancelConnect()

	pool, err := postgres.NewPool(connectCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	// Sebelum client dibuat, supaya log go-redis sejak koneksi pertama sudah lewat zap.
	redis.SetLogger(appLogger)
	redisClient, err := redis.NewClient(connectCtx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer func() {
		if err := redisClient.Close(); err != nil {
			appLogger.Error("close redis failed", zap.Error(err))
		}
	}()

	issuer, err := credential.NewIssuer(cfg.WebhookSecretKey)
	if err != nil {
		return fmt.Errorf("create credential issuer: %w", err)
	}
	tokens, err := token.NewManager(cfg.JWTSecret)
	if err != nil {
		return fmt.Errorf("create token manager: %w", err)
	}

	userRepo := postgres.NewUserRepository(pool)
	authService := auth.NewService(
		userRepo,
		postgres.NewRefreshTokenRepository(pool),
		password.Hasher{},
		issuer,
		tokens,
	)

	walletRepo := postgres.NewWalletRepository(pool)
	merchantRepo := postgres.NewMerchantRepository(pool)
	webhookRepo := postgres.NewWebhookRepository(pool)
	// webhookWake dibunyikan checkout yang berhasil, refund yang tercatat, dan kirim ulang dari panel
	// admin, supaya worker webhook langsung mengirim.
	webhookWake := worker.NewSignal()
	// callbackPolicy dipakai bersama create payment (override per invoice) dan dashboard merchant
	// (callback default), supaya aturan SSRF sama di kedua tempat callback diisi.
	callbackPolicy := callbackurl.Policy{
		RequireHTTPS: cfg.IsProduction(),
		AllowPrivate: cfg.Webhook.AllowPrivateTargets,
	}
	paymentService := payment.NewService(merchantRepo, postgres.NewPaymentRequestRepository(pool),
		payment.Config{Callback: callbackPolicy, Paid: webhookWake})
	webhookService := webhook.NewService(
		webhookRepo,
		webhookhttp.New(webhookhttp.Config{
			Timeout:      cfg.Webhook.Timeout,
			AllowPrivate: cfg.Webhook.AllowPrivateTargets,
		}),
		issuer,
		webhook.Config{
			Lease:       cfg.Webhook.Lease(),
			MaxAttempts: cfg.Webhook.MaxAttempts,
			RetryBase:   cfg.Webhook.RetryBase,
		},
	)

	router, err := httphandler.NewRouter(appLogger, httphandler.Dependencies{
		ReadinessChecks: []httphandler.ReadinessCheck{
			{Name: "postgres", Ping: pool.Ping},
			{Name: "redis", Ping: func(ctx context.Context) error { return redisClient.Ping(ctx).Err() }},
		},
		Auth:                 authService,
		Wallet:               wallet.NewService(walletRepo),
		Merchant:             merchant.NewService(merchantRepo, issuer, merchant.Config{Callback: callbackPolicy}),
		Payment:              paymentService,
		Refund:               refund.NewService(merchantRepo, postgres.NewRefundRepository(pool), webhookWake),
		Admin:                admin.NewService(userRepo, userRepo, walletRepo, webhookRepo, webhookWake),
		Topup:                newTopupService(cfg.Midtrans, walletRepo, pool, appLogger),
		AccessTokens:         tokens,
		APIKeys:              merchantRepo,
		RateLimiter:          ratelimit.NewLimiter(redisClient),
		Idempotency:          idempotency.NewStore(redisClient),
		TrustedProxies:       cfg.TrustedProxies,
		SecureCookies:        cfg.IsProduction(),
		PublicAppURL:         cfg.PublicAppURL,
		EnableAPIDocs:        cfg.EnableAPIDocs,
		EnableSimulatedTopup: cfg.EnableSimulatedTopup,
	})
	if err != nil {
		return fmt.Errorf("create router: %w", err)
	}

	// Worker latar belakang terikat ctx utama. Saat run selesai (shutdown maupun server error),
	// ctx dibatalkan lalu putaran yang sedang berjalan ditunggu. Defer ini didaftarkan setelah
	// pool.Close, jadi berjalan lebih dulu: pool baru ditutup setelah worker berhenti.
	var workers sync.WaitGroup
	defer func() {
		stop()
		workers.Wait()
	}()
	workers.Go(func() {
		worker.Run(ctx, appLogger, worker.PaymentExpiry(paymentService, appLogger,
			cfg.PaymentExpiry.Interval, cfg.PaymentExpiry.BatchSize))
	})
	workers.Go(func() {
		worker.Run(ctx, appLogger, worker.WebhookDelivery(webhookService, appLogger,
			cfg.Webhook.PollInterval, cfg.Webhook.Timeout, cfg.Webhook.Workers, webhookWake))
	})

	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           router,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          zap.NewStdLog(appLogger),
	}

	return serve(ctx, server, appLogger)
}

// newTopupService merakit top-up lewat Midtrans, atau mengembalikan nil bila MIDTRANS_SERVER_KEY
// kosong (hanya boleh di development): router lalu tidak memasang POST /wallet/topup.
// Return-nya bertipe interface httphandler.TopupService supaya nil di sini benar-benar nil bagi
// router; *wallet.TopupService nil yang dibungkus interface tidak sama dengan nil.
func newTopupService(cfg config.Midtrans, wallets *postgres.WalletRepository, pool *pgxpool.Pool, appLogger *zap.Logger) httphandler.TopupService {
	if !cfg.Enabled() {
		appLogger.Info("midtrans top-up disabled: MIDTRANS_SERVER_KEY is empty")
		return nil
	}
	gateway := midtrans.New(midtrans.Config{
		ServerKey:       cfg.ServerKey,
		Production:      cfg.Production,
		NotificationURL: cfg.NotificationURL,
		FinishURL:       cfg.FinishURL,
		Timeout:         cfg.Timeout,
	})
	return wallet.NewTopupService(wallets, postgres.NewTopupRepository(pool), gateway)
}

// serve menjalankan server sampai ctx selesai, lalu memberi request
// yang sedang berjalan waktu untuk selesai sebelum proses berhenti.
func serve(ctx context.Context, server *http.Server, appLogger *zap.Logger) error {
	serverErr := make(chan error, 1)
	go func() {
		appLogger.Info("server listening", zap.String("addr", server.Addr))
		serverErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("listen: %w", err)
	case <-ctx.Done():
		appLogger.Info("shutting down server")
	}

	// Context baru, karena ctx sudah selesai dan akan langsung membatalkan Shutdown
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-serverErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("listen: %w", err)
	}
	return nil
}
