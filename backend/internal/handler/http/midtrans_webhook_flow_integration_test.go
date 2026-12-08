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

// expectTopupLedger memastikan top-up orderID tercatat tepat satu baris ledger topup milik p,
// dengan reference_id = id top-up (sama dengan order ID) dan nominal amount.
func (f authFlow) expectTopupLedger(orderID string, p transferParty, amount string) {
	f.t.Helper()
	var n int
	var gotAmount string
	err := f.pool.QueryRow(f.t.Context(), `
		SELECT count(*), coalesce(max(amount::text), '') FROM transactions
		WHERE reference_id = $1::uuid AND type = 'topup' AND wallet_id = $2`, orderID, p.walletID).Scan(&n, &gotAmount)
	if err != nil {
		f.t.Fatalf("read topup ledger: %v", err)
	}
	if n != 1 || gotAmount != amount {
		f.t.Errorf("topup %s has %d ledger rows of %q, want 1 of %s", orderID, n, gotAmount, amount)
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
	settlement := midtransNotification(order, "200", "settlement", flowServerKey)

	// 1. Notifikasi palsu (ditandatangani key lain): 401, baris tidak berubah.
	flow.expectRejected(flow.sendMidtransNotification(midtransNotification(order, "200", "settlement", "SB-Mid-server-Attacker")),
		http.StatusUnauthorized, "INVALID_SIGNATURE", "forged notification")
	flow.expectTopupStatus(order, "pending", "forged notification")

	// 2. Order yang tidak ada di PayWaySim: 404, Midtrans akan mengirim ulang.
	flow.expectRejected(flow.sendMidtransNotification(midtransNotification("t112-smoke-1795868020", "200", "settlement", flowServerKey)),
		http.StatusNotFound, "TOPUP_NOT_FOUND", "unknown order")

	// 3. Status API tidak bisa ditanya: 502, saldo tidak bertambah walau notifikasinya settlement.
	flow.gateway.statusErr = domain.ErrPaymentGatewayUnavailable
	flow.expectRejected(flow.sendMidtransNotification(settlement), http.StatusBadGateway, "PAYMENT_GATEWAY_ERROR", "status API down")
	flow.expectTopupStatus(order, "pending", "status API down")
	flow.gateway.statusErr = nil

	// 4. Isi notifikasi tidak dipercaya: body bilang settlement, Midtrans bilang masih pending.
	flow.midtransSays(order, domain.PaymentPending, "pending")
	flow.expect(flow.sendMidtransNotification(settlement), http.StatusOK, "settlement body but still pending at Midtrans")
	flow.expectTopupStatus(order, "pending", "still pending")
	flow.expectBalance(budi, "0.00")
	// Halaman status (T3.4) melihat hal yang sama: masih pending, belum ada paid_at.
	if got := flow.topupStatus(budi, topup.TopupID); got.Status != "pending" || got.PaidAt != nil || got.ExpiresAt != topup.ExpiresAt {
		t.Errorf("GET topup = %+v, want pending without paid_at, expires_at %s", got, topup.ExpiresAt)
	}

	// 5. Midtrans menyatakan settlement: baris paid, saldo +Rp50.000, satu baris ledger topup.
	flow.midtransSays(order, domain.PaymentPaid, "settlement")
	flow.expect(flow.sendMidtransNotification(settlement), http.StatusOK, "settlement")
	flow.expectTopupStatus(order, "paid", "settlement")
	flow.expectBalance(budi, "50000.00")
	flow.expectTopupLedger(order, budi, "50000.00")
	if got := flow.topupStatus(budi, topup.TopupID); got.Status != "paid" || got.PaidAt == nil || got.Amount != "50000.00" {
		t.Errorf("GET topup = %+v, want paid Rp50.000 with paid_at", got)
	}
	// Top-up Budi tidak bisa dibaca user lain: 404 yang sama dengan top-up yang tidak ada.
	ani := flow.party("ani@example.com")
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: "/api/v1/wallet/topups/" + topup.TopupID, accessToken: ani.access}),
		http.StatusNotFound, "TOPUP_NOT_FOUND", "another user's topup")

	// 6. Notifikasi ganda: 200, saldo tidak bertambah lagi.
	flow.expect(flow.sendMidtransNotification(settlement), http.StatusOK, "duplicate settlement")
	flow.expectBalance(budi, "50000.00")
	flow.expectTopupLedger(order, budi, "50000.00")

	// 7. Anomali: Midtrans kini bilang expire untuk top-up yang sudah paid → 200 (mengulang tidak
	//    menolong), baris tetap paid, saldo tidak dikurangi.
	flow.midtransSays(order, domain.PaymentExpired, "expire")
	flow.expect(flow.sendMidtransNotification(midtransNotification(order, "407", "expire", flowServerKey)),
		http.StatusOK, "expire after paid")
	flow.expectTopupStatus(order, "paid", "expire after paid")
	flow.expectBalance(budi, "50000.00")

	// 8. Saldo bisa dipakai: GET /wallet menunjukkan Rp50.000 dari server.
	if got := decode[flowWallet](t, flow.send(call{method: http.MethodGet, path: "/api/v1/wallet", accessToken: budi.access})); got.Balance != "50000.00" {
		t.Errorf("GET /wallet balance = %q, want 50000.00", got.Balance)
	}
}

// Top-up yang kedaluwarsa tidak menambah saldo, termasuk bila Midtrans kemudian melaporkan settlement.
func TestMidtransNotificationFlow_Expired(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	order := decode[flowGatewayTopup](t, flow.sendGatewayTopup(budi, `{"amount":"50000"}`)).OrderID
	expire := midtransNotification(order, "407", "expire", flowServerKey)

	flow.midtransSays(order, domain.PaymentExpired, "expire")
	flow.expect(flow.sendMidtransNotification(expire), http.StatusOK, "expire")
	flow.expectTopupStatus(order, "expired", "expire")
	if got := flow.topupStatus(budi, order); got.Status != "expired" || got.PaidAt != nil {
		t.Errorf("GET topup = %+v, want expired without paid_at", got)
	}
	flow.expect(flow.sendMidtransNotification(expire), http.StatusOK, "duplicate expire")

	// Uang masuk untuk top-up yang sudah ditutup: 200 + log error, tidak dikredit otomatis.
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
// (yang kalah balapan bukan kegagalan), baris berakhir final, dan settlement mengkredit tepat sekali.
func TestMidtransNotificationFlow_ConcurrentDuplicates(t *testing.T) {
	tests := []struct {
		name        string
		outcome     domain.PaymentOutcome
		statusCode  string
		wantStatus  string
		wantBalance string
	}{
		{"expire", domain.PaymentExpired, "407", "expired", "0.00"},
		{"settlement", domain.PaymentPaid, "200", "paid", "50000.00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flow := newAuthFlow(t)
			budi := flow.party("budi@example.com")
			order := decode[flowGatewayTopup](t, flow.sendGatewayTopup(budi, `{"amount":"50000"}`)).OrderID
			flow.midtransSays(order, tt.outcome, tt.name)
			body := midtransNotification(order, tt.statusCode, tt.name, flowServerKey)

			const n = 20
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
			flow.expectTopupStatus(order, tt.wantStatus, "concurrent duplicates")
			flow.expectBalance(budi, tt.wantBalance)
		})
	}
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
