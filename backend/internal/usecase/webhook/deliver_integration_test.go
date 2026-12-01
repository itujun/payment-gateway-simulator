//go:build integration

package webhook

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/credential"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/external/webhookhttp"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhookevent"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhooksig"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMain(m *testing.M) {
	os.Exit(testdb.Run(m))
}

// Dari pembayaran sampai server merchant: Budi membayar invoice TokoKopi, percobaan pertama
// dijawab 500 lalu dicoba lagi setelah RetryBase, percobaan kedua dijawab 200. Semua bagian asli
// (PostgreSQL, enkripsi secret, tanda tangan, HTTP) kecuali jam dan server merchant.
func TestDeliverDue_EndToEnd(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	issuer, err := credential.NewIssuer(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}

	merchant := &fakeMerchantServer{statuses: []int{http.StatusInternalServerError, http.StatusOK}}
	server := httptest.NewServer(merchant)
	defer server.Close()

	// TokoKopi dengan kredensial asli, Budi dengan saldo Rp25.000, invoice Rp10.000 ke server tiruan.
	users := postgres.NewUserRepository(pool)
	creds := issuer.NewMerchantCredentials()
	_, toko, err := users.CreateUserWithMerchant(ctx, "toko@example.com", "hash", domain.Merchant{
		BusinessName:           "TokoKopi",
		APIKeyHash:             creds.APIKeyHash,
		APIKeyPrefix:           creds.APIKeyPrefix,
		WebhookSecretEncrypted: creds.WebhookSecretEncrypted,
	})
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	budi, err := users.CreateUserWithWallet(ctx, "budi@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	_, err = postgres.NewWalletRepository(pool).SimulatedTopup(ctx, domain.SimulatedTopupRequest{
		UserID: budi.ID, Amount: 2_500_000, ReferenceID: uuid.New(),
	})
	if err != nil {
		t.Fatalf("top up: %v", err)
	}
	payments := postgres.NewPaymentRequestRepository(pool)
	invoice, err := payments.CreatePaymentRequest(ctx, domain.PaymentRequestDraft{
		MerchantID: toko.ID, Amount: 1_000_000, CallbackURL: server.URL + "/webhook", TTL: 15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("create invoice: %v", err)
	}
	if _, err := payments.Checkout(ctx, domain.CheckoutRequest{
		PaymentRequestID: invoice.ID, UserID: budi.ID, ReferenceID: uuid.New(), Now: time.Now(),
	}); err != nil {
		t.Fatalf("checkout: %v", err)
	}

	// Sender asli; AllowPrivate karena server tiruan ada di 127.0.0.1.
	svc := NewService(postgres.NewWebhookRepository(pool),
		webhookhttp.New(webhookhttp.Config{Timeout: 2 * time.Second, AllowPrivate: true}),
		issuer, Config{Lease: 30 * time.Second, MaxAttempts: 5, RetryBase: time.Minute})
	now := time.Now()
	svc.now = func() time.Time { return now }
	svc.random = func() float64 { return 0.5 } // jitter netral: jeda pertama tepat satu menit

	// Putaran 1: merchant menjawab 500, event dijadwalkan ulang satu menit lagi.
	if n, err := svc.DeliverDue(ctx, 10, 2); n != 1 || err != nil {
		t.Fatalf("round 1 = %d, %v; want 1, nil", n, err)
	}
	if got := webhookRow(t, pool); got != "retrying 1 500 merchant answered HTTP 500" {
		t.Errorf("after round 1 = %q", got)
	}
	// Sebelum jedanya habis, tidak ada yang dikirim.
	now = now.Add(30 * time.Second)
	if n, err := svc.DeliverDue(ctx, 10, 2); n != 0 || err != nil {
		t.Fatalf("round before retry = %d, %v; want 0, nil", n, err)
	}

	// Putaran 2 setelah jeda: merchant menjawab 200.
	now = now.Add(30 * time.Second)
	if n, err := svc.DeliverDue(ctx, 10, 2); n != 1 || err != nil {
		t.Fatalf("round 2 = %d, %v; want 1, nil", n, err)
	}
	if got := webhookRow(t, pool); got != "delivered 2 200 -" {
		t.Errorf("after round 2 = %q", got)
	}

	// Merchant menerima dua kiriman event yang sama: body identik, ID sama, tanda tangan sah
	// dengan secret yang dilihat merchant di dashboard.
	secret, err := issuer.DecryptWebhookSecret(creds.WebhookSecretEncrypted)
	if err != nil {
		t.Fatalf("decrypt secret: %v", err)
	}
	got := merchant.received()
	if len(got) != 2 {
		t.Fatalf("merchant received %d requests, want 2", len(got))
	}
	for i, r := range got {
		if r.path != "/webhook" || r.contentType != "application/json" || r.eventType != "payment.succeeded" {
			t.Errorf("request %d = %s %s %s", i, r.path, r.contentType, r.eventType)
		}
		if err := webhooksig.Verify(secret, r.signature, r.body, now, webhooksig.DefaultTolerance); err != nil {
			t.Errorf("request %d signature: %v", i, err)
		}
	}
	if got[0].eventID != got[1].eventID || string(got[0].body) != string(got[1].body) {
		t.Errorf("retry differs: id %s vs %s, body\n%s\nvs\n%s", got[0].eventID, got[1].eventID, got[0].body, got[1].body)
	}
	if want := `"data":{"amount":"10000.00","status":"paid","paid_at":`; !strings.Contains(string(got[0].body), want) {
		t.Errorf("body %s\nwant data starting with %s", got[0].body, want)
	}

	// Event terkirim tidak pernah diklaim lagi.
	now = now.Add(time.Hour)
	if n, _ := svc.DeliverDue(ctx, 10, 2); n != 0 {
		t.Errorf("round after delivery claimed %d, want 0", n)
	}
}

// webhookRow meringkas satu-satunya baris webhook_logs: status, percobaan, kode HTTP, last_error.
func webhookRow(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var row string
	err := pool.QueryRow(t.Context(), `
		SELECT concat_ws(' ', status, attempt_count, coalesce(response_status_code::text, '-'),
			coalesce(last_error, '-'))
		FROM webhook_logs`).Scan(&row)
	if err != nil {
		t.Fatalf("read webhook_logs: %v", err)
	}
	return row
}

type receivedRequest struct {
	path, contentType, signature, eventID, eventType string
	body                                             []byte
}

// fakeMerchantServer menjawab dengan statuses berurutan dan mencatat setiap request.
type fakeMerchantServer struct {
	mu       sync.Mutex
	statuses []int
	requests []receivedRequest
}

func (f *fakeMerchantServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, receivedRequest{
		path:        r.URL.Path,
		contentType: r.Header.Get("Content-Type"),
		signature:   r.Header.Get(webhooksig.Header),
		eventID:     r.Header.Get(webhookevent.HeaderEventID),
		eventType:   r.Header.Get(webhookevent.HeaderEventType),
		body:        body,
	})
	status := f.statuses[min(len(f.requests), len(f.statuses))-1]
	f.mu.Unlock()
	w.WriteHeader(status)
}

func (f *fakeMerchantServer) received() []receivedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}
