package midtrans

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

const (
	sandboxSnapURL    = "https://app.sandbox.midtrans.com/snap/v1/transactions"
	productionSnapURL = "https://app.midtrans.com/snap/v1/transactions"
	// Status API (bagian Core API) ada di host berbeda dari Snap.
	sandboxAPIURL    = "https://api.sandbox.midtrans.com"
	productionAPIURL = "https://api.midtrans.com"

	// startTimeLayout adalah format expiry.start_time Snap, mis. "2026-11-28 17:13:40 +0700".
	startTimeLayout = "2006-01-02 15:04:05 -0700"
	// maxResponseBytes membatasi response yang dibaca. Response Midtrans hanya beberapa ratus byte;
	// batas ini mencegah server (atau proxy di depannya) membanjiri memori.
	maxResponseBytes = 64 << 10
)

// enabledPayments adalah metode bayar yang ditampilkan Snap. Hanya metode yang settlement-nya
// final: Permata VA, Mandiri Bill, dan Indomaret bisa berubah dari settlement menjadi deny setelah
// saldo dikredit, jadi tidak ikut. Bila daftar ini diperluas, kredit saldo (T1.15) wajib menangani
// pembalikan.
var enabledPayments = []string{"bca_va", "bni_va", "bri_va", "gopay", "shopeepay", "other_qris"}

// Config adalah pengaturan Client. Nilainya dari config.Midtrans.
type Config struct {
	// ServerKey dipakai sebagai Basic Auth. Rahasia: tidak pernah ikut pesan error.
	ServerKey string
	// Production memilih API Midtrans sungguhan; false berarti Sandbox.
	Production bool
	// NotificationURL opsional, dikirim sebagai header X-Override-Notification.
	NotificationURL string
	// FinishURL opsional, dikirim sebagai callbacks.finish.
	FinishURL string
	// Timeout membatasi satu panggilan ke Snap API.
	Timeout time.Duration
}

// Client adalah klien HTTP tipis untuk Midtrans (tanpa SDK midtrans-go: hanya dua endpoint yang
// dipakai, dan timeout serta error-nya bisa dikendalikan dan diuji sendiri). Mengimplementasikan
// domain.PaymentGateway.
type Client struct {
	http    *http.Client
	snapURL string
	apiURL  string
	cfg     Config
}

// New membuat Client. http.Client sengaja tanpa Timeout: batas waktu dipasang per panggilan lewat
// context, supaya timeout Midtrans bisa dibedakan dari request client yang batal.
func New(cfg Config) *Client {
	c := &Client{http: &http.Client{}, snapURL: sandboxSnapURL, apiURL: sandboxAPIURL, cfg: cfg}
	if cfg.Production {
		c.snapURL, c.apiURL = productionSnapURL, productionAPIURL
	}
	return c
}

type snapRequest struct {
	TransactionDetails transactionDetails `json:"transaction_details"`
	Expiry             snapExpiry         `json:"expiry"`
	EnabledPayments    []string           `json:"enabled_payments"`
	Callbacks          *snapCallbacks     `json:"callbacks,omitempty"`
}

type transactionDetails struct {
	OrderID string `json:"order_id"`
	// GrossAmount dalam rupiah utuh: IDR di Midtrans tidak menerima sen.
	GrossAmount int64 `json:"gross_amount"`
}

type snapExpiry struct {
	StartTime string `json:"start_time"`
	Unit      string `json:"unit"`
	Duration  int64  `json:"duration"`
}

type snapCallbacks struct {
	Finish string `json:"finish"`
}

type snapResponse struct {
	Token         string   `json:"token"`
	RedirectURL   string   `json:"redirect_url"`
	ErrorMessages []string `json:"error_messages"`
}

// CreatePaymentSession membuat transaksi Snap dan mengembalikan token serta URL pembayarannya.
// Error:
//   - permintaan tidak sah (nominal bersen, expiry bukan menit utuh, order ID kosong): error biasa
//     tanpa memanggil Midtrans, karena itu bug pemanggil.
//   - ctx pemanggil selesai: error membungkus ctx.Err() (context.Canceled atau DeadlineExceeded).
//   - semua kegagalan dari sisi Midtrans: membungkus domain.ErrPaymentGatewayUnavailable. Detail
//     aslinya ikut sebagai teks, bukan %w, supaya timeout Midtrans tidak terbaca sebagai
//     context.DeadlineExceeded milik pemanggil.
func (c *Client) CreatePaymentSession(ctx context.Context, req domain.PaymentSessionRequest) (domain.PaymentSession, error) {
	body, err := c.newSnapRequest(req)
	if err != nil {
		return domain.PaymentSession{}, err
	}

	header := http.Header{}
	header.Set("Content-Type", "application/json")
	if c.cfg.NotificationURL != "" {
		header.Set("X-Override-Notification", c.cfg.NotificationURL)
	}
	status, raw, err := c.call(ctx, http.MethodPost, c.snapURL, bytes.NewReader(body), header)
	if err != nil {
		return domain.PaymentSession{}, err
	}
	var out snapResponse
	decodeErr := json.Unmarshal(raw, &out)

	switch {
	case status != http.StatusCreated:
		detail := strings.Join(out.ErrorMessages, "; ")
		if detail == "" {
			detail = http.StatusText(status)
		}
		return domain.PaymentSession{}, gatewayError("HTTP %d: %s", status, detail)
	case decodeErr != nil:
		return domain.PaymentSession{}, gatewayError("HTTP 201 response is not valid JSON: %v", decodeErr)
	case out.Token == "" || out.RedirectURL == "":
		return domain.PaymentSession{}, gatewayError("HTTP 201 response without token or redirect_url")
	}
	return domain.PaymentSession{Token: out.Token, RedirectURL: out.RedirectURL}, nil
}

// newSnapRequest menyusun body JSON Snap. Permintaan yang tidak bisa dikirim apa adanya ditolak,
// bukan dibulatkan diam-diam.
func (c *Client) newSnapRequest(req domain.PaymentSessionRequest) ([]byte, error) {
	switch {
	case req.OrderID == "":
		return nil, errors.New("midtrans: empty order ID")
	case req.Amount <= 0 || req.Amount%100 != 0:
		return nil, fmt.Errorf("midtrans: amount %s is not positive whole rupiah", req.Amount)
	case req.Expiry < time.Minute || req.Expiry%time.Minute != 0:
		return nil, fmt.Errorf("midtrans: expiry %s is not whole minutes", req.Expiry)
	}

	r := snapRequest{
		TransactionDetails: transactionDetails{OrderID: req.OrderID, GrossAmount: int64(req.Amount / 100)},
		Expiry: snapExpiry{
			StartTime: req.StartTime.Format(startTimeLayout),
			Unit:      "minute",
			Duration:  int64(req.Expiry / time.Minute),
		},
		EnabledPayments: enabledPayments,
	}
	if c.cfg.FinishURL != "" {
		r.Callbacks = &snapCallbacks{Finish: c.cfg.FinishURL}
	}
	body, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("midtrans: encode request: %w", err)
	}
	return body, nil
}

// call mengirim satu request ke Midtrans dengan Basic Auth server key dan batas waktu Timeout,
// lalu membaca response-nya (maks. maxResponseBytes). header boleh nil. Kode HTTP selain 2xx
// bukan error di sini: arti tiap kode berbeda per endpoint, jadi diputuskan pemanggil.
func (c *Client) call(ctx context.Context, method, url string, body io.Reader, header http.Header) (int, []byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, method, url, body)
	if err != nil {
		return 0, nil, fmt.Errorf("midtrans: build request: %w", err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	req.SetBasicAuth(c.cfg.ServerKey, "") // "Basic " + base64("<server key>:")
	req.Header.Set("Accept", "application/json")

	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, callError(ctx, "send request: %v", err)
	}
	defer func() { _ = res.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return 0, nil, callError(ctx, "read HTTP %d response: %v", res.StatusCode, err)
	}
	return res.StatusCode, raw, nil
}

// callError membedakan ctx pemanggil yang selesai (request client batal atau habis waktu) dari
// Midtrans yang gagal atau lambat (melewati Timeout milik Client).
func callError(ctx context.Context, format string, args ...any) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("midtrans: %w", err)
	}
	return gatewayError(format, args...)
}

func gatewayError(format string, args ...any) error {
	return fmt.Errorf("midtrans: %w: %s", domain.ErrPaymentGatewayUnavailable, fmt.Sprintf(format, args...))
}
