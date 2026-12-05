//go:build integration

package httphandler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/external/webhookhttp"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhookevent"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhooksig"
)

// Test di file ini menjalankan satu siklus uang penuh dari sudut pandang TokoKopi: secret dibaca
// dari dashboard, invoice dibuat lewat Payment API, Budi membayar, refund diminta, dan setiap event
// diterima server merchant tiruan lewat HTTP sungguhan lalu diperiksa tanda tangannya dengan secret
// itu. Semua bagian PayWaySim asli (router, Redis, PostgreSQL, outbox, worker, enkripsi secret,
// tanda tangan, pengirim HTTP). Yang palsu hanya server merchant dan DNS: alamat callback_url
// dibelokkan ke server tiruan di 127.0.0.1.

// flowEnvelope dan dua bentuk data di bawahnya dibaca lewat struct lokal, bukan package
// webhookevent, supaya kontrak JSON yang berubah ketahuan, sama dengan response API.
type flowEnvelope struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	CreatedAt string          `json:"created_at"`
	Data      json.RawMessage `json:"data"`
}

type flowPaymentEvent struct {
	PaymentID string `json:"payment_id"`
	Amount    string `json:"amount"`
	Currency  string `json:"currency"`
	Status    string `json:"status"`
	PaidAt    string `json:"paid_at"`
}

type flowRefundEvent struct {
	RefundID    string  `json:"refund_id"`
	PaymentID   string  `json:"payment_id"`
	Amount      string  `json:"amount"`
	Status      string  `json:"status"`
	FailureCode *string `json:"failure_code"`
	Reason      *string `json:"reason"`
}

// flowWebhook adalah satu request yang sampai di server TokoKopi.
type flowWebhook struct {
	envelope flowEnvelope
	body     []byte
	// headerID dan headerType dari PayWaySim-Event-Id dan PayWaySim-Event-Type.
	headerID, headerType string
	// verifyErr adalah hasil webhooksig.Verify dengan secret dari GET /merchant/webhook-secret.
	verifyErr error
}

// flowMerchantServer adalah server TokoKopi: memeriksa tanda tangan seperti merchant sungguhan,
// mencatat setiap request, dan menjawab dengan statuses berurutan (status terakhir diulang).
type flowMerchantServer struct {
	secret   string
	statuses []int
	server   *httptest.Server

	mu       sync.Mutex
	received []flowWebhook
}

func newFlowMerchantServer(t *testing.T, secret string, statuses ...int) *flowMerchantServer {
	t.Helper()
	m := &flowMerchantServer{secret: secret, statuses: statuses}
	m.server = httptest.NewServer(m)
	t.Cleanup(m.server.Close)
	return m
}

func (m *flowMerchantServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	got := flowWebhook{
		body:       body,
		headerID:   r.Header.Get(webhookevent.HeaderEventID),
		headerType: r.Header.Get(webhookevent.HeaderEventType),
		verifyErr:  webhooksig.Verify(m.secret, r.Header.Get(webhooksig.Header), body, time.Now(), webhooksig.DefaultTolerance),
	}
	_ = json.Unmarshal(body, &got.envelope)

	m.mu.Lock()
	m.received = append(m.received, got)
	status := http.StatusOK
	if len(m.statuses) > 0 {
		status = m.statuses[min(len(m.received), len(m.statuses))-1]
	}
	m.mu.Unlock()
	// Merchant yang benar menolak tanda tangan palsu sebelum memproses apa pun.
	if got.verifyErr != nil {
		status = http.StatusBadRequest
	}
	w.WriteHeader(status)
}

// webhooks mengembalikan salinan semua request yang sudah diterima.
func (m *flowMerchantServer) webhooks() []flowWebhook {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]flowWebhook(nil), m.received...)
}

// redirectSender adalah pengirim HTTP asli PayWaySim yang alamatnya dibelokkan ke server
// tiruan, seperti DNS yang mengarahkan toko.example ke 127.0.0.1. Alamat asli dicatat supaya
// test bisa memastikan event dikirim ke callback_url invoice.
type redirectSender struct {
	real *webhookhttp.Sender
	to   string

	mu      sync.Mutex
	targets []string
}

func newRedirectSender(to string) *redirectSender {
	// AllowPrivate karena server tiruan ada di 127.0.0.1; pemeriksaan SSRF diuji di webhookhttp.
	return &redirectSender{real: webhookhttp.New(webhookhttp.Config{Timeout: 2 * time.Second, AllowPrivate: true}), to: to}
}

func (s *redirectSender) Send(ctx context.Context, rawURL string, header http.Header, body []byte) (int, error) {
	s.mu.Lock()
	s.targets = append(s.targets, rawURL)
	s.mu.Unlock()
	return s.real.Send(ctx, s.to, header, body)
}

func (s *redirectSender) sentTo() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.targets...)
}

func TestPaymentCycleFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")

	// 1. Pemilik TokoKopi membaca secret dari dashboard dan memasangnya di server toko.
	shop := newFlowMerchantServer(t, flow.webhookSecret(toko, "1. read the webhook secret"))
	sender := newRedirectSender(shop.server.URL + "/webhook")
	worker := flow.newFlowDeliverer(sender, 1)

	// 2. Budi top-up Rp25.000; TokoKopi membuat invoice Rp10.000 lewat Payment API.
	flow.expect(flow.sendTopup(budi, "topup-1", `{"amount":"25000.00"}`), http.StatusCreated, "2. top up")
	invoice := flow.invoice(toko, "10000.00")

	// 3. Budi membayar; tombol ditekan dua kali dengan key sama, uang berpindah sekali.
	paid := flow.pay(budi, invoice, "pay-1")
	flow.expect(paid, http.StatusCreated, "3. pay")
	paidAgain := flow.pay(budi, invoice, "pay-1")
	flow.expect(paidAgain, http.StatusCreated, "3. pay again with the same key")
	if paidAgain.Header().Get("Idempotent-Replayed") != "true" || paidAgain.Body.String() != paid.Body.String() {
		t.Errorf("3. second press = %s (replayed %q), want the first receipt replayed", paidAgain.Body.String(),
			paidAgain.Header().Get("Idempotent-Replayed"))
	}
	flow.expectBalance(budi, "15000.00")
	flow.expectMerchantBalance(toko, "10000.00")

	// 4. Worker mengirim payment.succeeded; TokoKopi menerima satu request bertanda tangan sah.
	flow.deliver(worker, 1, "4. deliver payment.succeeded")
	got := shop.webhooks()
	if len(got) != 1 {
		t.Fatalf("4. merchant received %d webhooks, want 1", len(got))
	}
	payment := expectSignedEvent[flowPaymentEvent](t, got[0], "payment.succeeded", "4")
	receipt := decode[flowCheckoutResult](t, paid)
	if payment.PaymentID != invoice || payment.Amount != "10000.00" || payment.Currency != "IDR" ||
		payment.Status != "paid" || payment.PaidAt != receipt.PaidAt {
		t.Errorf("4. payment data = %+v, want paid invoice %s of 10000.00 IDR at %s", payment, invoice, receipt.PaidAt)
	}

	// 5. TokoKopi me-refund lewat Payment API; retry dengan key sama diputar ulang.
	refunded := flow.sendRefund(refundAPIPath(invoice), toko.apiKey, "refund-1", `{"reason":"Barang rusak"}`)
	flow.expect(refunded, http.StatusCreated, "5. refund")
	refundedAgain := flow.sendRefund(refundAPIPath(invoice), toko.apiKey, "refund-1", `{"reason":"Barang rusak"}`)
	flow.expect(refundedAgain, http.StatusCreated, "5. refund again with the same key")
	if refundedAgain.Header().Get("Idempotent-Replayed") != "true" || refundedAgain.Body.String() != refunded.Body.String() {
		t.Errorf("5. retry = %s, want the first refund replayed", refundedAgain.Body.String())
	}
	refund := decode[flowRefund](t, refunded)
	flow.expectBalance(budi, "25000.00")
	flow.expectMerchantBalance(toko, "0.00")

	// 6. Worker mengirim refund.succeeded dengan data refund yang sama dengan response API.
	flow.deliver(worker, 1, "6. deliver refund.succeeded")
	got = shop.webhooks()
	if len(got) != 2 {
		t.Fatalf("6. merchant received %d webhooks, want 2", len(got))
	}
	event := expectSignedEvent[flowRefundEvent](t, got[1], "refund.succeeded", "6")
	if event.RefundID != refund.RefundID || event.PaymentID != invoice || event.Amount != "10000.00" ||
		event.Status != "succeeded" || event.FailureCode != nil || event.Reason == nil || *event.Reason != "Barang rusak" {
		t.Errorf("6. refund data = %+v, want refund %s of invoice %s with reason Barang rusak", event, refund.RefundID, invoice)
	}
	if got[0].envelope.ID == got[1].envelope.ID {
		t.Errorf("6. payment and refund share event ID %s", got[0].envelope.ID)
	}

	// 7. Tidak ada yang tersisa: keduanya delivered, dikirim ke callback_url invoice, invoice refunded.
	flow.deliver(worker, 0, "7. nothing left")
	flow.expectWebhookEvents(invoice, "payment.succeeded", "refund.succeeded")
	flow.expectStrings("SELECT status FROM webhook_logs WHERE payment_request_id = $1 ORDER BY id", invoice,
		[]string{"delivered", "delivered"}, "7. webhook statuses")
	flow.expectInvoiceStatus(invoice, "refunded")
	for i, target := range sender.sentTo() {
		if target != "https://toko.example/webhook" {
			t.Errorf("7. webhook %d sent to %q, want the invoice callback_url", i+1, target)
		}
	}
}

// Refund gagal karena saldo TokoKopi kurang tetap dikirim sebagai refund.failed. Server toko
// menjawab 500 sekali, jadi event yang sama dikirim ulang: ID dan body identik, tanda tangan baru
// tetap sah. Merchant membuang kiriman ganda lewat ID ini.
func TestPaymentCycleFlow_FailedRefundIsRedelivered(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	shop := newFlowMerchantServer(t, flow.webhookSecret(toko, "read the webhook secret"),
		http.StatusOK, http.StatusInternalServerError, http.StatusOK)
	worker := flow.newFlowDeliverer(newRedirectSender(shop.server.URL+"/webhook"), 2)

	flow.expect(flow.sendTopup(budi, "topup-1", `{"amount":"25000.00"}`), http.StatusCreated, "top up")
	invoice := flow.paidInvoice(toko, budi, "10000.00")
	flow.deliver(worker, 1, "1. deliver payment.succeeded")

	// 1. Saldo TokoKopi tinggal Rp9.999,99: refund dicoba dan gagal, uang tidak berpindah.
	flow.setMerchantBalance(toko, "9999.99")
	refunded := flow.sendRefund(dashboardRefundPath(invoice), toko.access, "refund-1", "")
	flow.expect(refunded, http.StatusCreated, "1. refund with too little balance")
	refund := decode[flowRefund](t, refunded)

	// 2. Percobaan pertama: TokoKopi menjawab 500, event dijadwalkan ulang.
	flow.deliver(worker, 1, "2. first attempt of refund.failed")
	flow.deliver(worker, 0, "2. not due yet")
	flow.makeWebhooksDue(invoice)

	// 3. Percobaan kedua: TokoKopi menjawab 200.
	flow.deliver(worker, 1, "3. second attempt of refund.failed")
	got := shop.webhooks()
	if len(got) != 3 {
		t.Fatalf("3. merchant received %d webhooks, want payment + refund twice", len(got))
	}
	first := expectSignedEvent[flowRefundEvent](t, got[1], "refund.failed", "3 (first copy)")
	// Kiriman ulang ditandatangani lagi saat dikirim, jadi tanda tangannya harus tetap sah.
	expectSignedEvent[flowRefundEvent](t, got[2], "refund.failed", "3 (second copy)")
	if first.RefundID != refund.RefundID || first.Status != "failed" || first.FailureCode == nil ||
		*first.FailureCode != "insufficient_merchant_balance" || first.Reason != nil {
		t.Errorf("3. refund data = %+v, want failed refund %s with insufficient_merchant_balance", first, refund.RefundID)
	}
	if got[1].envelope.ID != got[2].envelope.ID || string(got[1].body) != string(got[2].body) {
		t.Errorf("3. redelivery differs: id %s vs %s, body\n%s\nvs\n%s",
			got[1].envelope.ID, got[2].envelope.ID, got[1].body, got[2].body)
	}

	flow.expectStrings("SELECT status || ' ' || attempt_count FROM webhook_logs WHERE payment_request_id = $1 ORDER BY id",
		invoice, []string{"delivered 1", "delivered 2"}, "3. webhook statuses")
	flow.expectBalance(budi, "15000.00")
	flow.expectMerchantBalance(toko, "9999.99")
	flow.expectInvoiceStatus(invoice, "paid")
}

// expectSignedEvent memeriksa satu webhook seperti merchant yang benar: tanda tangan sah dengan
// secret dari dashboard, header sama dengan isi amplop, jenis sesuai, lalu membaca datanya.
func expectSignedEvent[T any](t *testing.T, w flowWebhook, wantType, step string) T {
	t.Helper()
	if w.verifyErr != nil {
		t.Errorf("%s: signature: %v", step, w.verifyErr)
	}
	if w.envelope.Type != wantType || w.headerType != wantType || w.headerID != w.envelope.ID || w.envelope.ID == "" {
		t.Errorf("%s: envelope %s %s, headers %s %s; want type %s and matching IDs",
			step, w.envelope.ID, w.envelope.Type, w.headerID, w.headerType, wantType)
	}
	var data T
	if err := json.Unmarshal(w.envelope.Data, &data); err != nil {
		t.Fatalf("%s: decode data %s: %v", step, w.envelope.Data, err)
	}
	return data
}

// makeWebhooksDue memajukan jadwal event retrying milik invoice ke masa lalu, supaya test tidak
// perlu menunggu jeda retry (sama gunanya dengan moveIntoPast untuk invoice).
func (f authFlow) makeWebhooksDue(paymentID string) {
	f.t.Helper()
	_, err := f.pool.Exec(f.t.Context(), `UPDATE webhook_logs SET next_retry_at = now() - interval '1 second'
		WHERE payment_request_id = $1 AND status = 'retrying'`, paymentID)
	if err != nil {
		f.t.Fatalf("make webhooks due: %v", err)
	}
}
