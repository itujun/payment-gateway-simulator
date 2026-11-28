//go:build integration

package httphandler

import (
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Test di file ini mengirim notifikasi Midtrans ke router asli, dengan baris topups di PostgreSQL
// asli dan signature yang diperiksa midtrans.Client asli. Hanya status API yang dipalsukan
// (flowGateway.statuses).

// midtransNotification membuat body notifikasi seperti Midtrans, ditandatangani dengan serverKey.
// Semua nilai teks; gross_amount bersen ".00" seperti notifikasi asli (T1.12).
func midtransNotification(orderID, statusCode, transactionStatus, serverKey string) string {
	const grossAmount = "50000.00"
	sum := sha512.Sum512([]byte(orderID + statusCode + grossAmount + serverKey))
	return `{"transaction_status":"` + transactionStatus + `","status_code":"` + statusCode + `",` +
		`"signature_key":"` + hex.EncodeToString(sum[:]) + `","payment_type":"bank_transfer",` +
		`"order_id":"` + orderID + `","gross_amount":"` + grossAmount + `","fraud_status":"accept","currency":"IDR"}`
}

// sendMidtransNotification mengirim body seperti server Midtrans: tanpa Authorization dan tanpa
// Idempotency-Key.
func (f authFlow) sendMidtransNotification(body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/midtrans", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// midtransSays mengatur jawaban status API untuk orderID: nominal Rp50.000 dan outcome.
func (f authFlow) midtransSays(orderID string, outcome domain.PaymentOutcome, gatewayStatus string) {
	if f.gateway.statuses == nil {
		f.gateway.statuses = map[string]domain.PaymentStatus{}
	}
	f.gateway.statuses[orderID] = domain.PaymentStatus{
		OrderID: orderID, Amount: 5_000_000, Outcome: outcome, GatewayStatus: gatewayStatus,
	}
}

// expectTopupStatus memastikan status baris top-up dengan order ID tersebut.
func (f authFlow) expectTopupStatus(orderID, want string, step string) {
	f.t.Helper()
	if got := f.topupRowByOrder(orderID).status; got != want {
		f.t.Errorf("%s: topup status = %q, want %q", step, got, want)
	}
}

func TestMidtransNotificationFlow(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	topup := decode[flowGatewayTopup](t, flow.sendGatewayTopup(budi, `{"amount":"50000"}`))
	order := topup.OrderID
	expire := midtransNotification(order, "407", "expire", flowServerKey)

	// 1. Notifikasi palsu (ditandatangani key lain): 401, baris tidak berubah.
	flow.expectRejected(flow.sendMidtransNotification(midtransNotification(order, "407", "expire", "SB-Mid-server-Attacker")),
		http.StatusUnauthorized, "INVALID_SIGNATURE", "forged notification")
	flow.expectTopupStatus(order, "pending", "forged notification")

	// 2. Order yang tidak ada di PayWaySim: 404, Midtrans akan mengirim ulang.
	flow.expectRejected(flow.sendMidtransNotification(midtransNotification("t112-smoke-1795868020", "200", "settlement", flowServerKey)),
		http.StatusNotFound, "TOPUP_NOT_FOUND", "unknown order")

	// 3. Status API tidak bisa ditanya: 502, baris tidak berubah walau notifikasinya expire.
	flow.gateway.statusErr = domain.ErrPaymentGatewayUnavailable
	flow.expectRejected(flow.sendMidtransNotification(expire), http.StatusBadGateway, "PAYMENT_GATEWAY_ERROR", "status API down")
	flow.expectTopupStatus(order, "pending", "status API down")
	flow.gateway.statusErr = nil

	// 4. Isi notifikasi tidak dipercaya: body bilang expire, Midtrans bilang masih pending → tetap pending.
	flow.midtransSays(order, domain.PaymentPending, "pending")
	flow.expect(flow.sendMidtransNotification(expire), http.StatusOK, "expire body but still pending at Midtrans")
	flow.expectTopupStatus(order, "pending", "still pending")

	// 5. Settlement: belum bisa dikredit (T1.15) → 500 supaya Midtrans mengirim ulang; baris dan saldo tetap.
	flow.midtransSays(order, domain.PaymentPaid, "settlement")
	flow.expectRejected(flow.sendMidtransNotification(midtransNotification(order, "200", "settlement", flowServerKey)),
		http.StatusInternalServerError, "INTERNAL_ERROR", "settlement before T1.15")
	flow.expectTopupStatus(order, "pending", "settlement before T1.15")

	// 6. Midtrans menyatakan expire: baris jadi expired.
	flow.midtransSays(order, domain.PaymentExpired, "expire")
	flow.expect(flow.sendMidtransNotification(expire), http.StatusOK, "expire")
	flow.expectTopupStatus(order, "expired", "expire")

	// 7. Notifikasi ganda: 200, tetap expired.
	flow.expect(flow.sendMidtransNotification(expire), http.StatusOK, "duplicate expire")
	flow.expectTopupStatus(order, "expired", "duplicate expire")

	// 8. Anomali: Midtrans kini bilang settlement untuk top-up yang sudah expired → 200 (mengulang
	//    tidak menolong), baris tetap expired, saldo tidak bertambah.
	flow.midtransSays(order, domain.PaymentPaid, "settlement")
	flow.expect(flow.sendMidtransNotification(midtransNotification(order, "200", "settlement", flowServerKey)),
		http.StatusOK, "settlement after expired")
	flow.expectTopupStatus(order, "expired", "settlement after expired")

	flow.expectBalance(budi, "0.00")
	if n := flow.ledgerRowCount(budi); n != 0 {
		t.Errorf("Budi has %d ledger rows, want 0", n)
	}
}

// deny, cancel, dan failure dari Midtrans menutup top-up sebagai failed.
func TestMidtransNotificationFlow_Failed(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	order := decode[flowGatewayTopup](t, flow.sendGatewayTopup(budi, `{"amount":"50000"}`)).OrderID

	flow.midtransSays(order, domain.PaymentFailed, "cancel")
	flow.expect(flow.sendMidtransNotification(midtransNotification(order, "200", "cancel", flowServerKey)), http.StatusOK, "cancel")
	flow.expectTopupStatus(order, "failed", "cancel")
}

// Body yang bukan notifikasi Midtrans: 400 tanpa menyentuh database.
func TestMidtransNotificationFlow_InvalidBody(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	order := decode[flowGatewayTopup](t, flow.sendGatewayTopup(budi, `{"amount":"50000"}`)).OrderID
	valid := midtransNotification(order, "407", "expire", flowServerKey)

	for name, body := range map[string]string{
		"not json":         `order_id=` + order,
		"amount as number": strings.Replace(valid, `"50000.00"`, `50000.00`, 1),
		"no signature":     strings.Replace(valid, `"signature_key"`, `"signature"`, 1),
	} {
		flow.expectRejected(flow.sendMidtransNotification(body), http.StatusBadRequest, "INVALID_REQUEST", name)
	}
	flow.expectTopupStatus(order, "pending", "invalid bodies")
}

// Midtrans bisa mengirim notifikasi yang sama berkali-kali hampir bersamaan. Semuanya dijawab 200
// (yang kalah balapan UPDATE bukan kegagalan), dan baris berakhir expired.
func TestMidtransNotificationFlow_ConcurrentDuplicates(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	order := decode[flowGatewayTopup](t, flow.sendGatewayTopup(budi, `{"amount":"50000"}`)).OrderID
	flow.midtransSays(order, domain.PaymentExpired, "expire")
	body := midtransNotification(order, "407", "expire", flowServerKey)

	const n = 10
	codes := make([]int, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			codes[i] = flow.sendMidtransNotification(body).Code
		})
	}
	close(start)
	wg.Wait()

	for i, code := range codes {
		if code != http.StatusOK {
			t.Errorf("notification %d: status %d, want 200", i, code)
		}
	}
	flow.expectTopupStatus(order, "expired", "concurrent duplicates")
}

// Notifikasi untuk top-up yang gagal dibuat di Snap: baris failed tetap failed walau Midtrans
// kemudian melaporkan transaksi itu expired.
func TestMidtransNotificationFlow_FinalStaysFinal(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	flow.gateway.err = errors.Join(domain.ErrPaymentGatewayUnavailable, errors.New("timeout"))
	flow.sendGatewayTopup(budi, `{"amount":"50000"}`)
	order := flow.gateway.requests[0].OrderID
	flow.gateway.err = nil

	flow.midtransSays(order, domain.PaymentExpired, "expire")
	flow.expect(flow.sendMidtransNotification(midtransNotification(order, "407", "expire", flowServerKey)), http.StatusOK, "expire after failed")
	flow.expectTopupStatus(order, "failed", "expire after failed")
}
