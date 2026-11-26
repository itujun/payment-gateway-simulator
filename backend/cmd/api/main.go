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
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/config"
	"github.com/itujun/payment-gateway-simulator/backend/internal/credential"
	httphandler "github.com/itujun/payment-gateway-simulator/backend/internal/handler/http"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"github.com/itujun/payment-gateway-simulator/backend/internal/password"
	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/redis"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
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

	authService := auth.NewService(
		postgres.NewUserRepository(pool),
		postgres.NewRefreshTokenRepository(pool),
		password.Hasher{},
		issuer,
		tokens,
	)

	router, err := httphandler.NewRouter(appLogger, httphandler.Dependencies{
		ReadinessChecks: []httphandler.ReadinessCheck{
			{Name: "postgres", Ping: pool.Ping},
			{Name: "redis", Ping: func(ctx context.Context) error { return redisClient.Ping(ctx).Err() }},
		},
		Auth:                 authService,
		Wallet:               wallet.NewService(postgres.NewWalletRepository(pool)),
		AccessTokens:         tokens,
		RateLimiter:          ratelimit.NewLimiter(redisClient),
		Idempotency:          idempotency.NewStore(redisClient),
		TrustedProxies:       cfg.TrustedProxies,
		SecureCookies:        cfg.IsProduction(),
		EnableAPIDocs:        cfg.EnableAPIDocs,
		EnableSimulatedTopup: cfg.EnableSimulatedTopup,
	})
	if err != nil {
		return fmt.Errorf("create router: %w", err)
	}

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
