// Package webhookhttp mengirim webhook PayWaySim ke callback_url merchant lewat HTTP, dengan
// perlindungan SSRF saat koneksi dibuat.
//
// callback_url sudah diperiksa saat diisi (usecase/callbackurl), tetapi nama domain bisa diarahkan
// DNS ke IP privat setelah itu (DNS rebinding). Karena itu IP diperiksa lagi di net.Dialer.Control,
// yang dipanggil setelah DNS di-resolve dan sebelum koneksi TCP dibuka, pada IP yang benar-benar
// akan dihubungi. Pemeriksaan ini yang menentukan; yang di input hanya memberi tahu merchant lebih
// awal.
package webhookhttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/netguard"
)

// maxResponseBody adalah batas body response merchant yang dibaca lalu dibuang. Dibaca supaya
// koneksi bisa dipakai ulang; dibatasi supaya merchant tidak bisa membuat worker membaca tanpa
// akhir.
const maxResponseBody = 4 << 10

// defaultUserAgent dipakai bila Config.UserAgent kosong.
const defaultUserAgent = "PayWaySim-Webhook/1.0"

// errBlocked membungkus domain.ErrWebhookTargetInvalid, jadi pengiriman ke alamat terlarang
// dianggap gagal permanen.
var errBlocked = fmt.Errorf("%w: address blocked (loopback, private, or link-local network)", domain.ErrWebhookTargetInvalid)

// Config adalah pengaturan Sender.
type Config struct {
	// Timeout membatasi satu percobaan: koneksi, TLS, header, dan body response.
	Timeout time.Duration
	// AllowPrivate mematikan pemeriksaan IP, hanya untuk penerima webhook di laptop saat
	// development (WEBHOOK_ALLOW_PRIVATE_TARGETS). Config menolak nilai true di production.
	AllowPrivate bool
	// UserAgent kosong berarti defaultUserAgent.
	UserAgent string
}

// Sender mengirim satu webhook per panggilan Send. Aman dipakai beberapa goroutine sekaligus.
type Sender struct {
	client    *http.Client
	timeout   time.Duration
	userAgent string
}

// New membuat Sender. Timeout harus lebih dari nol; panic bila tidak, karena itu salah rakit server.
func New(cfg Config) *Sender {
	if cfg.Timeout <= 0 {
		panic("webhookhttp: timeout must be positive")
	}
	dialer := &net.Dialer{Timeout: cfg.Timeout}
	if !cfg.AllowPrivate {
		dialer.Control = blockPrivate
	}
	transport := &http.Transport{
		// Proxy sengaja nil (bukan http.ProxyFromEnvironment): dengan proxy, yang dihubungi dialer
		// adalah proxy, sedangkan tujuan sebenarnya di-resolve proxy dan lolos dari Control.
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   cfg.Timeout,
		ResponseHeaderTimeout: cfg.Timeout,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       90 * time.Second,
	}
	userAgent := cfg.UserAgent
	if userAgent == "" {
		userAgent = defaultUserAgent
	}
	return &Sender{
		client: &http.Client{
			Transport: transport,
			// Redirect tidak diikuti: 3xx dicatat sebagai hasil percobaan. Mengikuti redirect
			// berarti merchant bisa menunjuk ulang ke alamat lain tanpa lewat pemeriksaan input,
			// dan isi webhook berpindah tangan tanpa diketahui.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		timeout:   cfg.Timeout,
		userAgent: userAgent,
	}
}

// blockPrivate dipasang di net.Dialer.Control. address berisi IP hasil DNS + port, mis.
// "10.0.0.5:443", dan dipanggil untuk setiap IP yang dicoba (termasuk saat satu nama punya
// beberapa IP).
func blockPrivate(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errBlocked
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || netguard.BlockedAddr(ip) {
		return errBlocked
	}
	return nil
}

// Send mengirim body sebagai POST application/json ke rawURL dengan header tambahan (mis.
// PayWaySim-Signature). Kembalian:
//   - status HTTP merchant dan nil bila ada response, apa pun statusnya (3xx/4xx/5xx juga);
//     pemanggil yang memutuskan berhasil atau tidak;
//   - 0 dan error yang membungkus domain.ErrWebhookTargetInvalid bila URL rusak atau alamat
//     diblokir (gagal permanen);
//   - 0 dan error lain bila koneksi gagal, timeout, atau ctx batal (boleh dicoba lagi).
//
// Pesan error tidak memuat URL lengkap, karena query string merchant bisa berisi token.
func (s *Sender) Send(ctx context.Context, rawURL string, header http.Header, body []byte) (int, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return 0, fmt.Errorf("%w: malformed url", domain.ErrWebhookTargetInvalid)
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("%w: %w", domain.ErrWebhookTargetInvalid, err)
	}
	for name, values := range header {
		for _, v := range values {
			req.Header.Add(name, v)
		}
	}
	// Dipasang setelah header pemanggil, supaya jenis isi dan identitas pengirim tidak tertimpa.
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", s.userAgent)

	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, domain.ErrWebhookTargetInvalid) {
			return 0, fmt.Errorf("send webhook to %s: %w", u.Host, errBlocked)
		}
		return 0, fmt.Errorf("send webhook to %s: %w", u.Host, unwrapURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBody))
	return resp.StatusCode, nil
}

// unwrapURLError membuang *url.Error, yang pesannya memuat URL lengkap.
func unwrapURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}
