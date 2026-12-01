package webhookhttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Server httptest selalu di 127.0.0.1, jadi test yang harus sampai ke server memakai
// AllowPrivate: true, sedangkan test penolakan memakai AllowPrivate: false.
func newSender(allowPrivate bool) *Sender {
	return New(Config{Timeout: 2 * time.Second, AllowPrivate: allowPrivate})
}

// countingServer menghitung request yang benar-benar sampai.
func countingServer(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

func TestSend_DeliversExactBodyAndHeaders(t *testing.T) {
	type received struct {
		method, uri, contentType, userAgent, signature string
		body                                           []byte
	}
	got := make(chan received, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- received{r.Method, r.RequestURI, r.Header.Get("Content-Type"), r.Header.Get("User-Agent"),
			r.Header.Get("PayWaySim-Signature"), body}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	// Body dikirim byte per byte apa adanya, karena tanda tangan dihitung dari teks ini.
	body := []byte(`{"id":"evt_1", "amount":"25000.50"}`)
	header := http.Header{}
	header.Set("PayWaySim-Signature", "t=1760000000,v1=abc")
	header.Set("Content-Type", "text/plain") // tidak boleh menimpa application/json
	status, err := newSender(true).Send(t.Context(), server.URL+"/hooks?src=paywaysim", header, body)

	if err != nil || status != http.StatusNoContent {
		t.Fatalf("Send = %d, %v, want 204, nil", status, err)
	}
	r := <-got
	if r.method != http.MethodPost || r.uri != "/hooks?src=paywaysim" {
		t.Errorf("request = %s %s, want POST /hooks?src=paywaysim", r.method, r.uri)
	}
	if string(r.body) != string(body) {
		t.Errorf("body = %s, want %s", r.body, body)
	}
	if r.contentType != "application/json" || r.userAgent != "PayWaySim-Webhook/1.0" || r.signature != "t=1760000000,v1=abc" {
		t.Errorf("headers = %q %q %q", r.contentType, r.userAgent, r.signature)
	}
}

// Status apa pun dari merchant adalah hasil percobaan, bukan error Send.
func TestSend_ReturnsMerchantStatus(t *testing.T) {
	for _, want := range []int{http.StatusOK, http.StatusBadRequest, http.StatusInternalServerError} {
		server, _ := countingServer(t, want)
		status, err := newSender(true).Send(t.Context(), server.URL, nil, []byte(`{}`))
		if err != nil || status != want {
			t.Errorf("Send = %d, %v, want %d, nil", status, err, want)
		}
	}
}

func TestSend_BlocksPrivateTargetsBeforeConnecting(t *testing.T) {
	server, hits := countingServer(t, http.StatusOK)
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]
	tests := []struct{ name, url string }{
		{name: "loopback ip", url: server.URL},
		// Nama domain lolos pemeriksaan input; IP hasil DNS-nya (127.0.0.1) yang ditolak saat dial.
		{name: "hostname resolving to loopback", url: "http://localhost:" + port + "/hook"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, err := newSender(false).Send(t.Context(), tt.url, nil, []byte(`{}`))
			if status != 0 || !errors.Is(err, domain.ErrWebhookTargetInvalid) {
				t.Errorf("Send = %d, %v, want 0, ErrWebhookTargetInvalid", status, err)
			}
		})
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("server received %d requests, want 0", n)
	}
}

func TestBlockPrivate(t *testing.T) {
	tests := []struct {
		address string
		blocked bool
	}{
		{address: "8.8.8.8:443", blocked: false},
		{address: "[2606:4700:4700::1111]:443", blocked: false},
		{address: "10.0.0.5:443", blocked: true},
		{address: "169.254.169.254:80", blocked: true},
		{address: "[::1]:8080", blocked: true},
		{address: "[::ffff:127.0.0.1]:80", blocked: true},
		{address: "not-an-address", blocked: true},
		{address: "localhost:80", blocked: true}, // Control selalu menerima IP; nama berarti ada yang aneh
	}
	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			err := blockPrivate("tcp", tt.address, nil)
			if got := err != nil; got != tt.blocked {
				t.Errorf("blockPrivate(%s) = %v, want blocked %v", tt.address, err, tt.blocked)
			}
			if err != nil && !errors.Is(err, domain.ErrWebhookTargetInvalid) {
				t.Errorf("err = %v, want ErrWebhookTargetInvalid", err)
			}
		})
	}
}

func TestSend_DoesNotFollowRedirects(t *testing.T) {
	target, targetHits := countingServer(t, http.StatusOK)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/internal", http.StatusFound)
	}))
	defer redirect.Close()

	status, err := newSender(true).Send(t.Context(), redirect.URL, nil, []byte(`{}`))

	if err != nil || status != http.StatusFound {
		t.Errorf("Send = %d, %v, want 302, nil", status, err)
	}
	if n := targetHits.Load(); n != 0 {
		t.Errorf("redirect target received %d requests, want 0", n)
	}
}

// Merchant yang mengirim body tanpa akhir tidak boleh menahan worker sampai timeout.
func TestSend_StopsReadingLargeResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := []byte(strings.Repeat("x", 1024))
		for r.Context().Err() == nil {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}))
	defer server.Close()
	sender := New(Config{Timeout: 5 * time.Second, AllowPrivate: true})

	start := time.Now()
	status, err := sender.Send(t.Context(), server.URL, nil, []byte(`{}`))

	if err != nil || status != http.StatusOK {
		t.Fatalf("Send = %d, %v, want 200, nil", status, err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Send took %v, want it to stop reading well before the 5s timeout", elapsed)
	}
}

// Header cepat lalu body setetes demi setetes: ResponseHeaderTimeout sudah lewat, jadi hanya
// Timeout per percobaan (context) yang menghentikannya.
func TestSend_TimeoutCoversSlowBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		for r.Context().Err() == nil {
			if _, err := w.Write([]byte("x")); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(200 * time.Millisecond)
		}
	}))
	defer server.Close()
	sender := New(Config{Timeout: 500 * time.Millisecond, AllowPrivate: true})

	start := time.Now()
	_, _ = sender.Send(t.Context(), server.URL, nil, []byte(`{}`))

	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("Send took %v, want it to stop at the 500ms timeout", elapsed)
	}
}

// Timeout dan ctx batal boleh dicoba lagi, jadi bukan ErrWebhookTargetInvalid.
func TestSend_RetryableFailures(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// Body dibaca habis dulu: server Go baru mendeteksi client yang putus (r.Context batal)
		// setelah body selesai dibaca. Batas 5 detik supaya server.Close tidak menunggu selamanya.
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	tests := []struct {
		name   string
		ctx    context.Context
		url    string
		sender *Sender
		want   error
	}{
		{name: "merchant too slow", ctx: t.Context(), url: slow.URL, sender: New(Config{Timeout: 100 * time.Millisecond, AllowPrivate: true})},
		{name: "connection refused", ctx: t.Context(), url: closedURL, sender: newSender(true)},
		{name: "caller canceled", ctx: canceled, url: slow.URL, sender: newSender(true), want: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, err := tt.sender.Send(tt.ctx, tt.url, nil, []byte(`{}`))
			if status != 0 || err == nil || errors.Is(err, domain.ErrWebhookTargetInvalid) {
				t.Errorf("Send = %d, %v, want 0 and a retryable error", status, err)
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestSend_InvalidURLIsPermanent(t *testing.T) {
	for _, raw := range []string{"", "toko.example/hook", "ftp://toko.example/hook", "https://", "https://user:pw@toko.example/hook", "https://toko.example/%zz"} {
		status, err := newSender(true).Send(t.Context(), raw, nil, []byte(`{}`))
		if status != 0 || !errors.Is(err, domain.ErrWebhookTargetInvalid) {
			t.Errorf("Send(%q) = %d, %v, want 0, ErrWebhookTargetInvalid", raw, status, err)
		}
	}
}

// Query string merchant bisa berisi token; pesan error hanya menyebut host.
func TestSend_ErrorHidesQuery(t *testing.T) {
	server, _ := countingServer(t, http.StatusOK)
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	_, blocked := newSender(false).Send(t.Context(), server.URL+"/hook?token=rahasia", nil, nil)
	_, refused := newSender(true).Send(t.Context(), closedURL+"/hook?token=rahasia", nil, nil)

	for name, err := range map[string]error{"blocked": blocked, "refused": refused} {
		if err == nil || strings.Contains(err.Error(), "rahasia") || strings.Contains(err.Error(), "/hook") {
			t.Errorf("%s: err = %v, want an error without path or query", name, err)
		}
	}
}

// Proxy dari env (HTTPS_PROXY) akan melewati pemeriksaan IP, karena dialer hanya melihat proxy.
func TestNew_IgnoresProxyEnvironment(t *testing.T) {
	transport, ok := newSender(false).client.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Errorf("transport proxy is set, want nil")
	}
}

func TestNew_RequiresTimeout(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("New without timeout did not panic")
		}
	}()
	New(Config{})
}
