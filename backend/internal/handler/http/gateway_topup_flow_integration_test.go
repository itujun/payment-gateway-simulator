//go:build integration

package httphandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/external/midtrans"
)

// Test di file ini menjalankan top-up Midtrans dari request HTTP sampai PostgreSQL asli. Snap dan
// status API diganti flowGateway (klien aslinya sudah diuji di package midtrans dan lewat smoke
// test ke sandbox); verifikasi signature tetap memakai midtrans.Client asli. Yang dibuktikan:
// baris topups ditulis sebelum Midtrans dipanggil, sesi Snap tersimpan, gateway yang gagal
// meninggalkan baris failed, saldo tidak pernah berubah di sini, dan notifikasi mengubah baris
// hanya sesuai status dari status API.

// flowServerKey adalah server key palsu untuk menandatangani notifikasi di test alur.
const flowServerKey = "SB-Mid-server-FlowTestOnlyNotARealKey"

// flowMidtrans memverifikasi notifikasi dengan kode asli (tanpa jaringan).
var flowMidtrans = midtrans.New(midtrans.Config{ServerKey: flowServerKey})

// flowGateway meniru Midtrans: Snap memberi sesi berisi order ID (atau err bila diisi) dan mencatat
// setiap permintaan; status API menjawab dari statuses. Notifikasi diverifikasi kode asli.
type flowGateway struct {
	err      error
	requests []domain.PaymentSessionRequest
	// onCall, bila diisi, dijalankan di dalam panggilan: test bisa memeriksa database tepat saat
	// Midtrans dipanggil, bukan sesudahnya.
	onCall func(req domain.PaymentSessionRequest)

	// statuses adalah jawaban status API per order ID; tanpa entri = ErrPaymentNotFound.
	// statusErr, bila diisi, menggantikan semua jawaban (Midtrans tidak bisa ditanya).
	statuses  map[string]domain.PaymentStatus
	statusErr error
}

func (g *flowGateway) CreatePaymentSession(_ context.Context, req domain.PaymentSessionRequest) (domain.PaymentSession, error) {
	g.requests = append(g.requests, req)
	if g.onCall != nil {
		g.onCall(req)
	}
	if g.err != nil {
		return domain.PaymentSession{}, g.err
	}
	return domain.PaymentSession{
		Token:       "token-" + req.OrderID,
		RedirectURL: "https://app.sandbox.midtrans.com/snap/v4/redirection/token-" + req.OrderID,
	}, nil
}

func (g *flowGateway) VerifyNotification(body []byte) (domain.PaymentNotification, error) {
	return flowMidtrans.VerifyNotification(body)
}

func (g *flowGateway) GetPaymentStatus(_ context.Context, orderID string) (domain.PaymentStatus, error) {
	if g.statusErr != nil {
		return domain.PaymentStatus{}, g.statusErr
	}
	status, ok := g.statuses[orderID]
	if !ok {
		return domain.PaymentStatus{}, domain.ErrPaymentNotFound
	}
	return status, nil
}

// flowGatewayTopup dibaca lewat struct lokal, bukan topupResponse, supaya nama field yang berubah ketahuan.
type flowGatewayTopup struct {
	TopupID     string `json:"topup_id"`
	OrderID     string `json:"order_id"`
	Amount      string `json:"amount"`
	Currency    string `json:"currency"`
	Status      string `json:"status"`
	SnapToken   string `json:"snap_token"`
	RedirectURL string `json:"redirect_url"`
	ExpiresAt   string `json:"expires_at"`
	CreatedAt   string `json:"created_at"`
}

// flowTopupStatus adalah body GET /wallet/topups/{id}.
type flowTopupStatus struct {
	TopupID   string  `json:"topup_id"`
	Amount    string  `json:"amount"`
	Status    string  `json:"status"`
	ExpiresAt string  `json:"expires_at"`
	PaidAt    *string `json:"paid_at"`
}

// topupStatus membaca status top-up lewat GET /wallet/topups/{id}, seperti halaman status frontend.
func (f authFlow) topupStatus(p transferParty, id string) flowTopupStatus {
	f.t.Helper()
	rec := f.send(call{method: http.MethodGet, path: "/api/v1/wallet/topups/" + id, accessToken: p.access})
	f.expect(rec, http.StatusOK, "get topup")
	if rec.Header().Get("Cache-Control") != "no-store" {
		f.t.Error("topup status is cacheable, want Cache-Control: no-store")
	}
	return decode[flowTopupStatus](f.t, rec)
}

// flowTopupRow adalah kolom topups yang dicek test; NULL dibaca sebagai teks kosong.
type flowTopupRow struct {
	walletID, amount, status, snapToken, redirectURL string
}

func TestMidtransTopupFlow(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	// Baris harus sudah tersimpan saat Midtrans dipanggil, supaya notifikasi selalu menemukannya.
	var rowExisted bool
	flow.gateway.onCall = func(req domain.PaymentSessionRequest) {
		rowExisted = flow.topupRowCount("order_id = $1", req.OrderID) == 1
	}

	// 1. Top-up dibuat: 201 dengan link pembayaran.
	rec := flow.sendGatewayTopup(budi, `{"amount":"50000"}`)
	flow.expect(rec, http.StatusCreated, "create topup")
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("response is cacheable, want Cache-Control: no-store")
	}
	got := decode[flowGatewayTopup](t, rec)
	if got.OrderID != got.TopupID || got.Amount != "50000.00" || got.Currency != "IDR" || got.Status != "pending" ||
		got.SnapToken != "token-"+got.OrderID || got.RedirectURL != "https://app.sandbox.midtrans.com/snap/v4/redirection/token-"+got.OrderID {
		t.Errorf("topup = %+v, want pending Rp50.000,00 with order_id = topup_id and the Snap session", got)
	}
	created, err := time.Parse(time.RFC3339Nano, got.CreatedAt)
	if err != nil || !strings.HasSuffix(got.CreatedAt, "Z") {
		t.Fatalf("created_at = %q, want RFC3339 in UTC (%v)", got.CreatedAt, err)
	}
	// Batas bayar = created_at dipotong ke detik + 60 menit, sama dengan yang dikirim ke Midtrans.
	start := created.Truncate(time.Second)
	if want := start.Add(time.Hour).Format(time.RFC3339); got.ExpiresAt != want {
		t.Errorf("expires_at = %q, want %q", got.ExpiresAt, want)
	}

	// 2. Midtrans menerima order yang sama, rupiah utuh, 60 menit dari created_at.
	if len(flow.gateway.requests) != 1 {
		t.Fatalf("gateway called %d times, want 1", len(flow.gateway.requests))
	}
	wantReq := domain.PaymentSessionRequest{OrderID: got.OrderID, Amount: 5_000_000, StartTime: start, Expiry: time.Hour}
	if req := flow.gateway.requests[0]; req.OrderID != wantReq.OrderID || req.Amount != wantReq.Amount ||
		!req.StartTime.Equal(wantReq.StartTime) || req.Expiry != wantReq.Expiry {
		t.Errorf("gateway request = %+v, want %+v", req, wantReq)
	}
	if !rowExisted {
		t.Error("topup row did not exist yet when Midtrans was called")
	}

	// 3. Baris di database: pending dengan sesi Snap, milik wallet Budi.
	row := flow.topupRow(got.TopupID)
	if row != (flowTopupRow{walletID: budi.walletID, amount: "50000.00", status: "pending",
		snapToken: got.SnapToken, redirectURL: got.RedirectURL}) {
		t.Errorf("row = %+v, want Budi's pending topup with the Snap session", row)
	}

	// 4. Saldo dan ledger tidak berubah: saldo baru bertambah setelah pembayaran terverifikasi.
	flow.expectBalance(budi, "0.00")
	if n := flow.ledgerRowCount(budi); n != 0 {
		t.Errorf("Budi has %d ledger rows, want 0", n)
	}

	// 5. Top-up kedua (atau retry): baris baru dengan order_id baru, tanpa Idempotency-Key.
	second := decode[flowGatewayTopup](t, flow.sendGatewayTopup(budi, `{"amount":"50000"}`))
	if second.OrderID == "" || second.OrderID == got.OrderID {
		t.Errorf("second order_id = %q, want a new one (first %q)", second.OrderID, got.OrderID)
	}
	if n := flow.topupRowCount("wallet_id = $1", budi.walletID); n != 2 {
		t.Errorf("Budi has %d topups, want 2", n)
	}
}

// Midtrans gagal: client menerima 502 tanpa detail, dan barisnya ditandai failed supaya tidak
// menggantung sebagai pending yang tidak bisa dibayar.
func TestMidtransTopupFlow_GatewayFails(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	flow.gateway.err = errors.Join(domain.ErrPaymentGatewayUnavailable, errors.New("HTTP 401: Unauthorized"))

	rec := flow.sendGatewayTopup(budi, `{"amount":"50000"}`)
	flow.expectRejected(rec, http.StatusBadGateway, "PAYMENT_GATEWAY_ERROR", "gateway failed")
	if strings.Contains(rec.Body.String(), "401") {
		t.Errorf("response leaks the Midtrans detail: %s", rec.Body)
	}

	if len(flow.gateway.requests) != 1 {
		t.Fatalf("gateway called %d times, want 1", len(flow.gateway.requests))
	}
	row := flow.topupRowByOrder(flow.gateway.requests[0].OrderID)
	if row.status != "failed" || row.snapToken != "" || row.redirectURL != "" {
		t.Errorf("row = %+v, want failed without a Snap session", row)
	}
	flow.expectBalance(budi, "0.00")
}

// Penolakan sebelum baris top-up dibuat: tidak ada baris, Midtrans tidak dipanggil.
func TestMidtransTopupFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")

	for name, body := range map[string]string{
		"cents":         `{"amount":"50000.50"}`,
		"below minimum": `{"amount":"9999"}`,
		"bad format":    `{"amount":"50.000"}`,
	} {
		flow.expectRejected(flow.sendGatewayTopup(budi, body), http.StatusBadRequest, "VALIDATION_ERROR", name)
	}

	if _, err := flow.pool.Exec(t.Context(), "UPDATE users SET is_active = false WHERE id = $1", budi.userID); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	flow.expectRejected(flow.sendGatewayTopup(budi, `{"amount":"50000"}`), http.StatusForbidden, "ACCOUNT_DISABLED", "disabled account")

	rec := flow.send(call{method: http.MethodPost, path: "/api/v1/auth/register/merchant", body: map[string]string{
		"email": "toko@example.com", "password": flowPassword, "business_name": "TokoKopi",
	}})
	flow.expect(rec, http.StatusCreated, "register merchant")
	merchant := flow.login("toko@example.com")
	rec = flow.send(call{method: http.MethodPost, path: "/api/v1/wallet/topup", body: map[string]string{"amount": "50000"}, accessToken: merchant.access})
	flow.expectRejected(rec, http.StatusForbidden, "FORBIDDEN", "merchant topup")

	if n := flow.topupRowCount("true"); n != 0 {
		t.Errorf("topups has %d rows, want 0", n)
	}
	if len(flow.gateway.requests) != 0 {
		t.Errorf("gateway called %d times, want 0", len(flow.gateway.requests))
	}
}

// sendGatewayTopup mengirim POST /wallet/topup tanpa Idempotency-Key, seperti frontend nanti.
func (f authFlow) sendGatewayTopup(p transferParty, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/wallet/topup", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.access)
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f authFlow) topupRow(id string) flowTopupRow {
	f.t.Helper()
	return f.readTopupRow("id = $1", id)
}

func (f authFlow) topupRowByOrder(orderID string) flowTopupRow {
	f.t.Helper()
	return f.readTopupRow("order_id = $1", orderID)
}

func (f authFlow) readTopupRow(where string, arg any) flowTopupRow {
	f.t.Helper()
	var r flowTopupRow
	err := f.pool.QueryRow(f.t.Context(), `
		SELECT wallet_id::text, amount::text, status, coalesce(snap_token, ''), coalesce(redirect_url, '')
		FROM topups WHERE `+where, arg).Scan(&r.walletID, &r.amount, &r.status, &r.snapToken, &r.redirectURL)
	if err != nil {
		f.t.Fatalf("read topup (%s): %v", where, err)
	}
	return r
}

// topupRowCount menghitung baris topups yang cocok dengan where (args untuk parameternya).
func (f authFlow) topupRowCount(where string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), "SELECT count(*) FROM topups WHERE "+where, args...).Scan(&n); err != nil {
		f.t.Fatalf("count topups: %v", err)
	}
	return n
}

func (f authFlow) ledgerRowCount(p transferParty) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), "SELECT count(*) FROM transactions WHERE wallet_id = $1", p.walletID).Scan(&n); err != nil {
		f.t.Fatalf("count ledger rows: %v", err)
	}
	return n
}
