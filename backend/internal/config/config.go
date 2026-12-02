package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Nilai yang valid untuk APP_ENV.
const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

const (
	defaultPort = 8080
	maxPort     = 65535
	// Panjang kunci rahasia dalam byte: AES-256 untuk webhook secret, HMAC-SHA256 untuk JWT.
	secretKeySize = 32

	defaultMidtransTimeout = 8 * time.Second
	// maxMidtransTimeout jauh di bawah write timeout server (30 detik di main.go), supaya error
	// Midtrans masih sempat dijawab ke client, dan di bawah batas tunggu webhook Midtrans (15 detik).
	maxMidtransTimeout = 15 * time.Second
	// Key Midtrans Sandbox berawalan "SB-". Akun sandbox lama bisa punya key tanpa prefix ini,
	// jadi yang ditolak hanya kombinasi yang pasti salah: key sandbox dengan MIDTRANS_ENV=production.
	midtransSandboxKeyPrefix = "SB-"

	// Scanner auto-expire invoice. Checkout memeriksa expires_at sendiri, jadi scanner hanya
	// merapikan status untuk daftar invoice; satu menit sudah cukup.
	defaultPaymentExpiryInterval = time.Minute
	minPaymentExpiryInterval     = time.Second
	maxPaymentExpiryInterval     = time.Hour
	// Satu batch = satu UPDATE; batch besar menahan lock baris lebih lama.
	defaultPaymentExpiryBatchSize = 500
	maxPaymentExpiryBatchSize     = 10_000

	// Pengiriman webhook ke merchant. Timeout membatasi satu percobaan; merchant yang lebih lambat
	// dicatat gagal dan dicoba lagi. Maksimal 30 detik supaya event yang menggantung cepat dilepas.
	defaultWebhookTimeout = 10 * time.Second
	maxWebhookTimeout     = 30 * time.Second
	// Jumlah pengiriman bersamaan, sekaligus jumlah event per putaran.
	defaultWebhookWorkers = 5
	maxWebhookWorkers     = 50
	// Jarak antar putaran bila tidak dibangunkan checkout. Event baru biasanya langsung dikirim
	// lewat Wake; interval menjaga retry yang jatuh tempo dan event dari server lain.
	defaultWebhookPollInterval = 5 * time.Second
	maxWebhookPollInterval     = time.Minute
	// Retry: percobaan ke-n yang gagal dicoba lagi setelah RETRY_BASE·2^(n-1) (±20% jitter),
	// percobaan ke-MAX_ATTEMPTS yang gagal menjadi failed. Bawaan 5 percobaan (PRD US3.3): jeda
	// 30 dtk, 1 mnt, 2 mnt, 4 mnt. Kedua batas atas membuat jeda terpanjang (1 jam·2^18) tetap
	// muat di time.Duration.
	defaultWebhookMaxAttempts = 5
	maxWebhookMaxAttempts     = 20
	defaultWebhookRetryBase   = 30 * time.Second
	maxWebhookRetryBase       = time.Hour
	// webhookLeaseMargin ditambahkan ke timeout untuk lease: cukup untuk menyimpan hasil (5 detik
	// di usecase webhook) dan selisih jam, supaya worker yang hidup selalu selesai sebelum
	// event-nya bisa diklaim worker lain.
	webhookLeaseMargin = 15 * time.Second
)

// Nilai yang valid untuk MIDTRANS_ENV.
const (
	MidtransSandbox    = "sandbox"
	MidtransProduction = "production"
)

// Config adalah seluruh konfigurasi aplikasi yang sudah tervalidasi.
type Config struct {
	Env         string
	Port        int
	DatabaseURL string
	RedisURL    string
	// WebhookSecretKey mengenkripsi webhook secret merchant di database.
	WebhookSecretKey []byte
	// JWTSecret menandatangani access token login dashboard.
	JWTSecret []byte
	// TrustedProxies adalah IP atau CIDR reverse proxy (mis. Caddy) yang boleh mengisi
	// header X-Forwarded-For. Kosong berarti tidak ada: IP klien diambil dari koneksi.
	TrustedProxies []string
	// EnableAPIDocs menyalakan Swagger UI di /api/docs/. Mati bila tidak diisi.
	EnableAPIDocs bool
	// EnableSimulatedTopup memasang endpoint top-up simulasi: saldo bertambah tanpa pembayaran,
	// jalur cadangan demo bila Midtrans Sandbox bermasalah. Mati bila tidak diisi.
	EnableSimulatedTopup bool
	// PublicAppURL adalah alamat frontend (tanpa garis miring di akhir), mis.
	// https://paywaysim.example. Dipakai menyusun checkout_url invoice: PublicAppURL + "/pay/{id}".
	// Kosong berarti checkout_url bernilai null.
	PublicAppURL string
	// Midtrans adalah koneksi ke Midtrans Snap API untuk top-up.
	Midtrans Midtrans
	// PaymentExpiry mengatur scanner auto-expire invoice.
	PaymentExpiry PaymentExpiry
	// Webhook mengatur pengiriman webhook PayWaySim ke merchant.
	Webhook Webhook
}

// Webhook adalah pengaturan webhook PayWaySim ke callback_url merchant.
type Webhook struct {
	// AllowPrivateTargets mematikan perlindungan SSRF: callback_url boleh mengarah ke localhost
	// dan IP privat, untuk penerima webhook di laptop saat development. Ditolak di production.
	AllowPrivateTargets bool
	// Timeout membatasi satu percobaan kirim (koneksi sampai body response).
	Timeout time.Duration
	// Workers adalah jumlah pengiriman bersamaan dan jumlah event per putaran.
	Workers int
	// PollInterval adalah jarak antar putaran worker.
	PollInterval time.Duration
	// MaxAttempts adalah jumlah percobaan sebelum event menjadi failed.
	MaxAttempts int
	// RetryBase adalah jeda setelah percobaan pertama gagal; berlipat dua setiap kegagalan.
	RetryBase time.Duration
}

// Lease adalah lama event yang diklaim tidak boleh diklaim worker lain. Selalu lebih panjang
// dari Timeout, jadi klaim ulang hanya terjadi bila worker berhenti di tengah pengiriman.
func (w Webhook) Lease() time.Duration {
	return w.Timeout + webhookLeaseMargin
}

// PaymentExpiry adalah pengaturan scanner yang menandai expired invoice pending yang batas
// bayarnya sudah lewat.
type PaymentExpiry struct {
	// Interval adalah jarak antar putaran scanner.
	Interval time.Duration
	// BatchSize adalah jumlah invoice paling banyak yang ditandai dalam satu UPDATE.
	BatchSize int
}

// Midtrans adalah konfigurasi Midtrans Snap API. Lingkungan Midtrans terpisah dari APP_ENV:
// PayWaySim di production pun tetap memakai Midtrans Sandbox (tanpa uang asli).
type Midtrans struct {
	// ServerKey rahasia: Basic Auth ke Snap API dan kunci signature notifikasi. Kosong hanya boleh
	// di development, dan berarti top-up lewat Midtrans mati (lihat Enabled).
	ServerKey string
	// Production true bila MIDTRANS_ENV=production (API Midtrans sungguhan, uang asli).
	Production bool
	// NotificationURL dikirim per transaksi lewat header X-Override-Notification. Kosong berarti
	// Midtrans memakai Notification URL di dashboard.
	NotificationURL string
	// FinishURL adalah halaman frontend tujuan browser setelah selesai di Snap (callbacks.finish).
	// Kosong berarti Finish URL di dashboard.
	FinishURL string
	// Timeout membatasi satu panggilan HTTP ke Midtrans.
	Timeout time.Duration
}

// Enabled melaporkan apakah top-up lewat Midtrans bisa dipakai, yaitu bila server key diisi.
func (m Midtrans) Enabled() bool {
	return m.ServerKey != ""
}

// Load membaca environment variable dan mengembalikan semua pelanggaran sekaligus,
// supaya aplikasi gagal saat startup, bukan di tengah request.
func Load() (*Config, error) {
	env, envErr := parseEnv(os.Getenv("APP_ENV"))
	port, portErr := parsePort(os.Getenv("PORT"))
	databaseURL, databaseErr := requireEnv("DATABASE_URL")
	redisURL, redisErr := requireEnv("REDIS_URL")
	webhookSecretKey, webhookSecretKeyErr := parseSecretKey("WEBHOOK_SECRET_ENCRYPTION_KEY")
	jwtSecret, jwtSecretErr := parseSecretKey("JWT_SECRET")
	keyReuseErr := requireDistinctKeys(jwtSecret, webhookSecretKey)
	trustedProxies, trustedProxiesErr := parseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
	enableAPIDocs, enableAPIDocsErr := parseFlag("ENABLE_API_DOCS")
	enableSimulatedTopup, enableSimulatedTopupErr := parseFlag("ENABLE_SIMULATED_TOPUP")
	publicAppURL, publicAppURLErr := parsePublicAppURL(os.Getenv("PUBLIC_APP_URL"))
	midtrans, midtransErr := parseMidtrans(env)
	paymentExpiry, paymentExpiryErr := parsePaymentExpiry()
	webhook, webhookErr := parseWebhook(env)
	if err := errors.Join(envErr, portErr, databaseErr, redisErr, webhookSecretKeyErr, jwtSecretErr, keyReuseErr,
		trustedProxiesErr, enableAPIDocsErr, enableSimulatedTopupErr, publicAppURLErr, midtransErr,
		paymentExpiryErr, webhookErr); err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	return &Config{
		Env:                  env,
		Port:                 port,
		DatabaseURL:          databaseURL,
		RedisURL:             redisURL,
		WebhookSecretKey:     webhookSecretKey,
		JWTSecret:            jwtSecret,
		TrustedProxies:       trustedProxies,
		EnableAPIDocs:        enableAPIDocs,
		EnableSimulatedTopup: enableSimulatedTopup,
		PublicAppURL:         publicAppURL,
		Midtrans:             midtrans,
		PaymentExpiry:        paymentExpiry,
		Webhook:              webhook,
	}, nil
}

// LoadDatabaseURL hanya membaca DATABASE_URL, untuk perintah yang cukup butuh database
// (cmd/admin). Server tetap memakai Load, yang memvalidasi semua variable.
func LoadDatabaseURL() (string, error) {
	databaseURL, err := requireEnv("DATABASE_URL")
	if err != nil {
		return "", fmt.Errorf("load config: %w", err)
	}
	return databaseURL, nil
}

// IsProduction melaporkan apakah aplikasi berjalan di production.
func (c *Config) IsProduction() bool {
	return c.Env == EnvProduction
}

func requireEnv(name string) (string, error) {
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	return value, nil
}

func parseEnv(raw string) (string, error) {
	switch raw {
	case "":
		return EnvDevelopment, nil
	case EnvDevelopment, EnvProduction:
		return raw, nil
	default:
		return "", fmt.Errorf("APP_ENV must be %q or %q, got %q", EnvDevelopment, EnvProduction, raw)
	}
}

func parsePort(raw string) (int, error) {
	if raw == "" {
		return defaultPort, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > maxPort {
		return 0, fmt.Errorf("PORT must be a number between 1 and %d, got %q", maxPort, raw)
	}
	return port, nil
}

// parseWebhook membaca pengaturan webhook. WEBHOOK_ALLOW_PRIVATE_TARGETS=true di production
// ditolak (bukan sekadar peringatan): tanpa perlindungan SSRF, merchant bisa membuat server
// PayWaySim mengirim request ke metadata cloud atau PostgreSQL/Redis di jaringan yang sama.
// WEBHOOK_TIMEOUT, WEBHOOK_WORKERS, WEBHOOK_POLL_INTERVAL, WEBHOOK_MAX_ATTEMPTS, dan
// WEBHOOK_RETRY_BASE opsional dengan nilai bawaan.
func parseWebhook(env string) (Webhook, error) {
	allowPrivate, err := parseFlag("WEBHOOK_ALLOW_PRIVATE_TARGETS")
	if err != nil {
		return Webhook{}, err
	}
	if allowPrivate && env == EnvProduction {
		return Webhook{}, errors.New("WEBHOOK_ALLOW_PRIVATE_TARGETS must be false when APP_ENV=production")
	}
	w := Webhook{
		AllowPrivateTargets: allowPrivate,
		Timeout:             defaultWebhookTimeout,
		Workers:             defaultWebhookWorkers,
		PollInterval:        defaultWebhookPollInterval,
		MaxAttempts:         defaultWebhookMaxAttempts,
		RetryBase:           defaultWebhookRetryBase,
	}
	var errs []error
	if raw := os.Getenv("WEBHOOK_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < time.Second || d > maxWebhookTimeout {
			errs = append(errs, fmt.Errorf("WEBHOOK_TIMEOUT must be a duration from 1s to %s (e.g. 10s), got %q", maxWebhookTimeout, raw))
		}
		w.Timeout = d
	}
	if raw := os.Getenv("WEBHOOK_WORKERS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxWebhookWorkers {
			errs = append(errs, fmt.Errorf("WEBHOOK_WORKERS must be a number from 1 to %d, got %q", maxWebhookWorkers, raw))
		}
		w.Workers = n
	}
	if raw := os.Getenv("WEBHOOK_POLL_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < time.Second || d > maxWebhookPollInterval {
			errs = append(errs, fmt.Errorf("WEBHOOK_POLL_INTERVAL must be a duration from 1s to %s (e.g. 5s), got %q", maxWebhookPollInterval, raw))
		}
		w.PollInterval = d
	}
	if raw := os.Getenv("WEBHOOK_MAX_ATTEMPTS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxWebhookMaxAttempts {
			errs = append(errs, fmt.Errorf("WEBHOOK_MAX_ATTEMPTS must be a number from 1 to %d, got %q", maxWebhookMaxAttempts, raw))
		}
		w.MaxAttempts = n
	}
	if raw := os.Getenv("WEBHOOK_RETRY_BASE"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < time.Second || d > maxWebhookRetryBase {
			errs = append(errs, fmt.Errorf("WEBHOOK_RETRY_BASE must be a duration from 1s to %s (e.g. 30s), got %q", maxWebhookRetryBase, raw))
		}
		w.RetryBase = d
	}
	if err := errors.Join(errs...); err != nil {
		return Webhook{}, err
	}
	return w, nil
}

// parseFlag membaca env bernilai "true" atau "false"; kosong berarti false.
// Sengaja lebih ketat dari strconv.ParseBool (yang juga menerima "1", "t", "TRUE"), supaya
// salah ketik seperti "ture" ketahuan saat startup, bukan diam-diam dianggap mati.
func parseFlag(name string) (bool, error) {
	switch raw := os.Getenv(name); raw {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("%s must be \"true\" or \"false\", got %q", name, raw)
	}
}

// parseSecretKey membaca kunci rahasia 32 byte dalam base64, dibuat dengan: openssl rand -base64 32.
// Nilai env tidak pernah ikut pesan error, karena isinya rahasia.
func parseSecretKey(name string) ([]byte, error) {
	raw, err := requireEnv(name)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != secretKeySize {
		return nil, fmt.Errorf("%s must be base64 of exactly %d bytes (generate with: openssl rand -base64 %d)", name, secretKeySize, secretKeySize)
	}
	return key, nil
}

// requireDistinctKeys menolak satu kunci yang dipakai untuk dua tugas: bila kunci itu bocor,
// penyerang langsung bisa memalsukan login sekaligus membuka webhook secret semua merchant.
func requireDistinctKeys(jwtSecret, webhookSecretKey []byte) error {
	// Kunci kosong sudah dilaporkan parseSecretKey; bytes.Equal(nil, nil) juga bernilai true.
	if jwtSecret != nil && bytes.Equal(jwtSecret, webhookSecretKey) {
		return errors.New("JWT_SECRET and WEBHOOK_SECRET_ENCRYPTION_KEY must be different keys")
	}
	return nil
}

// parseTrustedProxies membaca daftar IP atau CIDR yang dipisah koma, mis. "172.18.0.0/16,10.0.0.5".
// Prefix /0 ditolak: mempercayai semua alamat sama saja membiarkan client memalsukan IP-nya.
func parseTrustedProxies(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var proxies []string
	for entry := range strings.SplitSeq(raw, ",") {
		entry = strings.TrimSpace(entry)
		prefix, err := parseAddrOrPrefix(entry)
		if err != nil || prefix.Bits() == 0 {
			return nil, fmt.Errorf("TRUSTED_PROXIES must be a comma-separated list of IPs or CIDRs (not /0), got %q", entry)
		}
		proxies = append(proxies, entry)
	}
	return proxies, nil
}

// parseAddrOrPrefix menerima IP tunggal (dianggap /32 atau /128) maupun CIDR.
func parseAddrOrPrefix(entry string) (netip.Prefix, error) {
	if strings.Contains(entry, "/") {
		return netip.ParsePrefix(entry)
	}
	addr, err := netip.ParseAddr(entry)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// parseMidtrans membaca semua env MIDTRANS_* dan mengembalikan semua pelanggarannya sekaligus.
// parsePublicAppURL membaca alamat frontend. Yang membuka checkout_url adalah browser pelanggan,
// jadi http (localhost) boleh. Hanya origin (skema + host + port) yang diterima: path, query, atau
// fragment akan merusak checkout_url yang disusun dengan menambah "/pay/{id}".
func parsePublicAppURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	trimmed := strings.TrimSuffix(raw, "/")
	u, err := url.Parse(trimmed)
	if err != nil || !isAbsoluteURL(trimmed, "http", "https") || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("PUBLIC_APP_URL must be an http:// or https:// origin without a path, e.g. https://paywaysim.example, got %q", raw)
	}
	return trimmed, nil
}

// appEnv adalah hasil parseEnv: di production server key wajib, karena top-up adalah fitur utama.
// Nilai server key tidak pernah ikut pesan error.
func parseMidtrans(appEnv string) (Midtrans, error) {
	m := Midtrans{
		ServerKey:       os.Getenv("MIDTRANS_SERVER_KEY"),
		NotificationURL: os.Getenv("MIDTRANS_NOTIFICATION_URL"),
		FinishURL:       os.Getenv("MIDTRANS_FINISH_URL"),
	}
	var errs []error

	switch raw := os.Getenv("MIDTRANS_ENV"); raw {
	case "", MidtransSandbox:
	case MidtransProduction:
		m.Production = true
	default:
		errs = append(errs, fmt.Errorf("MIDTRANS_ENV must be %q or %q, got %q", MidtransSandbox, MidtransProduction, raw))
	}

	if m.ServerKey == "" && appEnv == EnvProduction {
		errs = append(errs, errors.New("MIDTRANS_SERVER_KEY is required when APP_ENV=production"))
	}
	if m.Production && strings.HasPrefix(m.ServerKey, midtransSandboxKeyPrefix) {
		errs = append(errs, errors.New("MIDTRANS_ENV=production but MIDTRANS_SERVER_KEY is a sandbox key (starts with SB-)"))
	}
	// Midtrans menghubungi alamat ini dari internet, jadi wajib https dan bukan alamat relatif.
	if m.NotificationURL != "" && !isAbsoluteURL(m.NotificationURL, "https") {
		errs = append(errs, fmt.Errorf("MIDTRANS_NOTIFICATION_URL must be an absolute https:// URL, got %q", m.NotificationURL))
	}
	// Yang membuka alamat ini browser user, bukan server Midtrans, jadi http (localhost) boleh.
	if m.FinishURL != "" && !isAbsoluteURL(m.FinishURL, "http", "https") {
		errs = append(errs, fmt.Errorf("MIDTRANS_FINISH_URL must be an absolute http:// or https:// URL, got %q", m.FinishURL))
	}

	m.Timeout = defaultMidtransTimeout
	if raw := os.Getenv("MIDTRANS_TIMEOUT"); raw != "" {
		timeout, err := time.ParseDuration(raw)
		if err != nil || timeout <= 0 || timeout > maxMidtransTimeout {
			errs = append(errs, fmt.Errorf("MIDTRANS_TIMEOUT must be a duration above 0 and at most %s (e.g. 8s), got %q", maxMidtransTimeout, raw))
		}
		m.Timeout = timeout
	}

	if err := errors.Join(errs...); err != nil {
		return Midtrans{}, err
	}
	return m, nil
}

// parsePaymentExpiry membaca PAYMENT_EXPIRY_INTERVAL dan PAYMENT_EXPIRY_BATCH_SIZE; keduanya
// opsional dan memakai nilai bawaan bila kosong.
func parsePaymentExpiry() (PaymentExpiry, error) {
	p := PaymentExpiry{Interval: defaultPaymentExpiryInterval, BatchSize: defaultPaymentExpiryBatchSize}
	var errs []error

	if raw := os.Getenv("PAYMENT_EXPIRY_INTERVAL"); raw != "" {
		interval, err := time.ParseDuration(raw)
		if err != nil || interval < minPaymentExpiryInterval || interval > maxPaymentExpiryInterval {
			errs = append(errs, fmt.Errorf("PAYMENT_EXPIRY_INTERVAL must be a duration from %s to %s (e.g. 1m), got %q",
				minPaymentExpiryInterval, maxPaymentExpiryInterval, raw))
		}
		p.Interval = interval
	}
	if raw := os.Getenv("PAYMENT_EXPIRY_BATCH_SIZE"); raw != "" {
		size, err := strconv.Atoi(raw)
		if err != nil || size < 1 || size > maxPaymentExpiryBatchSize {
			errs = append(errs, fmt.Errorf("PAYMENT_EXPIRY_BATCH_SIZE must be a number from 1 to %d, got %q",
				maxPaymentExpiryBatchSize, raw))
		}
		p.BatchSize = size
	}

	if err := errors.Join(errs...); err != nil {
		return PaymentExpiry{}, err
	}
	return p, nil
}

// isAbsoluteURL melaporkan apakah raw adalah URL lengkap (skema + host) dengan salah satu skema schemes.
func isAbsoluteURL(raw string, schemes ...string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && slices.Contains(schemes, u.Scheme)
}
