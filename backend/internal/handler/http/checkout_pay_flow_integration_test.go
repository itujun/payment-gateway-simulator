//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Test di file ini membayar invoice lewat POST /api/v1/payments/:id/pay, dari request HTTP sampai
// Redis (catatan idempotency) dan PostgreSQL (saldo, ledger, status invoice) asli. Yang dibuktikan:
// setiap pembayaran memindahkan uang paling banyak sekali, retry dengan key lama maupun baru
// mendapat struk yang sama, dan penolakan yang disimpan atau dilepas sesuai aturan middleware.

// flowCheckoutResult dibaca lewat struct lokal, bukan checkoutResultResponse, supaya nama field
// yang berubah ketahuan.
type flowCheckoutResult struct {
	PaymentID    string `json:"payment_id"`
	Status       string `json:"status"`
	Amount       string `json:"amount"`
	Currency     string `json:"currency"`
	PaidAt       string `json:"paid_at"`
	ReferenceID  string `json:"reference_id"`
	WalletID     string `json:"wallet_id"`
	BalanceAfter string `json:"balance_after"`
}

func TestPayInvoiceFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "25000.00")
	invoiceA := flow.invoice(toko, "10000.00")
	invoiceB := flow.invoice(toko, "5000.00")

	// 1. Budi membayar invoice A: saldo pindah ke TokoKopi, dua baris ledger satu reference.
	first := flow.pay(budi, invoiceA, "budi-1")
	flow.expect(first, http.StatusCreated, "1. pay")
	if first.Header().Get("Idempotent-Replayed") != "" {
		t.Error("1. first payment is marked as replayed")
	}
	if got := first.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("1. Cache-Control = %q, want no-store", got)
	}
	receipt := decode[flowCheckoutResult](t, first)
	wantReference := referenceFor(budi, "payment-checkout", "budi-1")
	if receipt.PaymentID != invoiceA || receipt.Status != "paid" || receipt.Amount != "10000.00" ||
		receipt.Currency != "IDR" || !strings.HasSuffix(receipt.PaidAt, "Z") ||
		receipt.ReferenceID != wantReference || receipt.WalletID != budi.walletID || receipt.BalanceAfter != "15000.00" {
		t.Errorf("1. receipt = %+v, want invoice %s paid by wallet %s, reference %s, balance_after 15000.00",
			receipt, invoiceA, budi.walletID, wantReference)
	}
	flow.expectBalance(budi, "15000.00")
	flow.expectMerchantBalance(toko, "10000.00")
	flow.expectLedgerRows(wantReference, 2)
	if page := decode[flowCheckout](t, flow.checkoutPage(budi.access, invoiceA)); page.Status != "paid" || !page.PaidByMe {
		t.Errorf("1. checkout page = %+v, want paid by me", page)
	}

	// 2. Response hilang, aplikasi retry dengan key yang sama: Redis memutar ulang struk yang sama.
	replay := flow.pay(budi, invoiceA, "budi-1")
	flow.expect(replay, http.StatusCreated, "2. retry with the same key")
	if replay.Header().Get("Idempotent-Replayed") != "true" {
		t.Error("2. retry with the same key is not marked as replayed")
	}
	if replay.Body.String() != first.Body.String() {
		t.Errorf("2. body = %s\nwant the first receipt %s", replay.Body.String(), first.Body.String())
	}

	// 3. Budi membuka aplikasi lagi dan menekan bayar dengan key baru: lolos middleware, lalu
	//    repository melihat invoice sudah dibayar Budi dan menyusun struk lama. Body identik,
	//    hanya tanpa header replay; reference_id tetap milik pembayaran pertama.
	again := flow.pay(budi, invoiceA, "budi-2")
	flow.expect(again, http.StatusCreated, "3. pay again with a new key")
	if again.Header().Get("Idempotent-Replayed") != "" {
		t.Error("3. receipt came from Redis, but the key is new")
	}
	if again.Body.String() != first.Body.String() {
		t.Errorf("3. body = %s\nwant the first receipt %s", again.Body.String(), first.Body.String())
	}
	flow.expectLedgerRows(referenceFor(budi, "payment-checkout", "budi-2"), 0)

	// 4. Key yang sama untuk invoice lain: ID invoice ikut sidik jari, jadi bukan struk A.
	rec := flow.pay(budi, invoiceB, "budi-1")
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "4. same key, other invoice")
	flow.expectInvoiceStatus(invoiceB, "pending")

	flow.expectBalance(budi, "15000.00")
	flow.expectMerchantBalance(toko, "10000.00")
}

// Invoice yang sudah dibayar Budi ditolak untuk Sari dengan 409. Jawaban itu tidak disimpan, jadi
// Sari boleh memakai key yang sama untuk invoice lain.
func TestPayInvoiceFlow_PaidByAnotherUser(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	sari := flow.party("sari@example.com")
	flow.setBalance(budi, "25000.00")
	flow.setBalance(sari, "25000.00")
	invoiceA := flow.invoice(toko, "10000.00")
	invoiceB := flow.invoice(toko, "5000.00")
	flow.expect(flow.pay(budi, invoiceA, "budi-1"), http.StatusCreated, "budi pays A")

	rec := flow.pay(sari, invoiceA, "sari-1")
	flow.expectRejected(rec, http.StatusConflict, "PAYMENT_ALREADY_PAID", "sari pays A")
	flow.expectBalance(sari, "25000.00")
	if page := decode[flowCheckout](t, flow.checkoutPage(sari.access, invoiceA)); page.Status != "paid" || page.PaidByMe {
		t.Errorf("sari's checkout page = %+v, want paid, not by her", page)
	}

	rec = flow.pay(sari, invoiceB, "sari-1")
	flow.expect(rec, http.StatusCreated, "sari reuses the key for B")
	flow.expectBalance(sari, "20000.00")
	flow.expectMerchantBalance(toko, "15000.00")
}

// Penolakan aturan bisnis (422) disimpan 24 jam: retry dengan key yang sama mendapat 422 yang sama
// walau keadaannya sudah berubah. Saldo, ledger, dan status invoice tidak berubah.
func TestPayInvoiceFlow_RejectionsAreReplayed(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "5000.00")

	// 1. Saldo kurang. Setelah saldo diisi, key yang sama tetap menerima 422 tersimpan; key baru
	//    dibutuhkan untuk mencoba lagi (satu key = satu niat).
	invoice := flow.invoice(toko, "10000.00")
	rec := flow.pay(budi, invoice, "budi-1")
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "INSUFFICIENT_BALANCE", "1. insufficient balance")
	flow.setBalance(budi, "50000.00")
	rec = flow.pay(budi, invoice, "budi-1")
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "INSUFFICIENT_BALANCE", "1. same key after top-up")
	if rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Error("1. stored 422 is not marked as replayed")
	}
	flow.expectInvoiceStatus(invoice, "pending")
	flow.expect(flow.pay(budi, invoice, "budi-2"), http.StatusCreated, "1. new key after top-up")

	// 2. Lewat batas sebelum scanner berjalan: ditolak walau baris masih pending.
	expired := flow.invoice(toko, "10000.00")
	flow.moveIntoPast(expired)
	rec = flow.pay(budi, expired, "budi-3")
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "PAYMENT_EXPIRED", "2. expired before the scanner")
	flow.expectInvoiceStatus(expired, "pending")

	flow.expectBalance(budi, "40000.00")
	flow.expectMerchantBalance(toko, "10000.00")
}

// Sepuluh request kembar (key sama) bersamaan: tepat satu diproses handler, uang pindah sekali.
func TestPayInvoiceFlow_ConcurrentSameKey(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "25000.00")
	invoice := flow.invoice(toko, "10000.00")

	recs := sendTogether(10, func() *httptest.ResponseRecorder {
		return flow.pay(budi, invoice, "budi-twin")
	})
	expectProcessedOnce(t, recs)
	flow.expectBalance(budi, "15000.00")
	flow.expectMerchantBalance(toko, "10000.00")
	flow.expectLedgerRows(referenceFor(budi, "payment-checkout", "budi-twin"), 2)
}

// Catatan Redis bisa hilang. Retry untuk invoice yang sama dijawab dari status invoice, dan key
// yang sama untuk invoice lain ditolak UNIQUE (reference_id, type) di ledger.
func TestPayInvoiceFlow_LedgerBackstop(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "25000.00")
	invoiceA := flow.invoice(toko, "10000.00")
	invoiceB := flow.invoice(toko, "5000.00")
	first := flow.pay(budi, invoiceA, "budi-1")
	flow.expect(first, http.StatusCreated, "first payment")

	// 1. Redis lupa, invoice sama: handler jalan lagi, repository mengembalikan struk lama.
	flow.forgetIdempotencyKey(budi, "payment-checkout", "budi-1")
	rec := flow.pay(budi, invoiceA, "budi-1")
	flow.expect(rec, http.StatusCreated, "1. retry after Redis lost the key")
	if rec.Header().Get("Idempotent-Replayed") != "" {
		t.Error("1. response came from Redis, but the key was deleted")
	}
	if rec.Body.String() != first.Body.String() {
		t.Errorf("1. body = %s\nwant the first receipt %s", rec.Body.String(), first.Body.String())
	}

	// 2. Redis lupa, invoice lain: reference_id sama sudah ada di ledger.
	flow.forgetIdempotencyKey(budi, "payment-checkout", "budi-1")
	rec = flow.pay(budi, invoiceB, "budi-1")
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "2. reused key caught by the ledger")
	flow.expectInvoiceStatus(invoiceB, "pending")

	flow.expectBalance(budi, "15000.00")
	flow.expectMerchantBalance(toko, "10000.00")
	flow.expectLedgerRows(referenceFor(budi, "payment-checkout", "budi-1"), 2)
}

func TestPayInvoiceFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "25000.00")
	invoice := flow.invoice(toko, "10000.00")

	// Kredensial: hanya access token role user.
	rec := flow.sendPay(toko.access, invoice, "toko-1")
	flow.expectRejected(rec, http.StatusForbidden, "FORBIDDEN", "merchant token")
	rec = flow.sendPay(toko.apiKey, invoice, "toko-2")
	flow.expectRejected(rec, http.StatusUnauthorized, "UNAUTHORIZED", "api key")
	rec = flow.sendPay(budi.access, invoice, "")
	flow.expectRejected(rec, http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED", "without Idempotency-Key")

	// Invoice yang tidak bisa ditemukan.
	rec = flow.pay(budi, uuid.NewString(), "budi-1")
	flow.expectRejected(rec, http.StatusNotFound, "PAYMENT_NOT_FOUND", "unknown invoice")
	rec = flow.pay(budi, "not-a-uuid", "budi-2")
	flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", "malformed id")

	// Akun dinonaktifkan setelah token terbit: dicek di transaction pembayaran.
	flow.setActive(toko.userID, false)
	rec = flow.pay(budi, invoice, "budi-3")
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "MERCHANT_INACTIVE", "merchant disabled")
	flow.setActive(toko.userID, true)
	flow.setActive(budi.userID, false)
	rec = flow.pay(budi, invoice, "budi-4")
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "payer disabled")

	flow.expectInvoiceStatus(invoice, "pending")
	flow.expectMerchantBalance(toko, "0.00")
	var rows int
	if err := flow.pool.QueryRow(t.Context(), "SELECT count(*) FROM transactions").Scan(&rows); err != nil {
		t.Fatalf("count ledger rows: %v", err)
	}
	if rows != 0 {
		t.Errorf("ledger rows = %d, want 0 after all rejections", rows)
	}
}

// invoice membuat invoice TokoKopi lewat Payment API dan mengembalikan ID-nya.
func (f authFlow) invoice(m flowMerchant, amount string) string {
	f.t.Helper()
	rec := f.sendPayment(paymentAPIPath, m.apiKey, uuid.NewString(),
		`{"amount":"`+amount+`","callback_url":"https://toko.example/webhook","expires_in":900}`)
	f.expect(rec, http.StatusCreated, "create invoice")
	return decode[flowPayment](f.t, rec).PaymentID
}

// pay membayar invoice paymentID sebagai p dengan Idempotency-Key tertentu.
func (f authFlow) pay(p transferParty, paymentID, idempotencyKey string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.sendPay(p.access, paymentID, idempotencyKey)
}

// sendPay mengirim POST /payments/:id/pay tanpa body. idempotencyKey kosong berarti header tidak dikirim.
func (f authFlow) sendPay(credential, paymentID, idempotencyKey string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/"+paymentID+"/pay", nil)
	req.Header.Set("Authorization", "Bearer "+credential)
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// expectMerchantBalance membaca saldo merchant langsung di database (belum ada endpoint saldo merchant).
func (f authFlow) expectMerchantBalance(m flowMerchant, want string) {
	f.t.Helper()
	var got string
	err := f.pool.QueryRow(f.t.Context(), "SELECT balance::text FROM merchants WHERE user_id = $1", m.userID).Scan(&got)
	if err != nil {
		f.t.Fatalf("merchant balance: %v", err)
	}
	if got != want {
		f.t.Errorf("merchant balance = %s, want %s", got, want)
	}
}

func (f authFlow) expectInvoiceStatus(paymentID, want string) {
	f.t.Helper()
	var got string
	if err := f.pool.QueryRow(f.t.Context(), "SELECT status FROM payment_requests WHERE id = $1", paymentID).Scan(&got); err != nil {
		f.t.Fatalf("invoice status: %v", err)
	}
	if got != want {
		f.t.Errorf("invoice %s status = %s, want %s", paymentID, got, want)
	}
}

// moveIntoPast membuat batas bayar invoice lewat tanpa menjalankan scanner.
func (f authFlow) moveIntoPast(paymentID string) {
	f.t.Helper()
	_, err := f.pool.Exec(f.t.Context(), `
		UPDATE payment_requests
		SET created_at = now() - interval '1 hour', expires_at = now() - interval '1 second'
		WHERE id = $1`, paymentID)
	if err != nil {
		f.t.Fatalf("move invoice into the past: %v", err)
	}
}

func (f authFlow) setActive(userID string, active bool) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), "UPDATE users SET is_active = $2 WHERE id = $1", userID, active); err != nil {
		f.t.Fatalf("set is_active: %v", err)
	}
}
