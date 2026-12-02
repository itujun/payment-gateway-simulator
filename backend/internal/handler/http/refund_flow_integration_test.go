//go:build integration

package httphandler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Test di file ini me-refund invoice lewat kedua pintu (Payment API dengan API key dan dashboard
// dengan JWT), dari request HTTP sampai Redis (catatan idempotency) dan PostgreSQL (saldo, ledger,
// refunds, outbox webhook) asli. Yang dibuktikan: uang refund pindah paling banyak sekali, kedua
// pintu berbagi catatan idempotency, refund failed adalah hasil yang tersimpan, dan penolakan tidak
// meninggalkan jejak.

// flowRefund dibaca lewat struct lokal, bukan refundResponse, supaya nama field yang berubah ketahuan.
type flowRefund struct {
	RefundID    string  `json:"refund_id"`
	PaymentID   string  `json:"payment_id"`
	MerchantID  string  `json:"merchant_id"`
	Amount      string  `json:"amount"`
	Currency    string  `json:"currency"`
	Status      string  `json:"status"`
	FailureCode *string `json:"failure_code"`
	Reason      *string `json:"reason"`
	ReferenceID string  `json:"reference_id"`
	ProcessedAt string  `json:"processed_at"`
}

func TestRefundFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "25000.00")
	invoice := flow.paidInvoice(toko, budi, "10000.00")
	const body = `{"reason":"  Barang rusak  "}`

	// 1. Server TokoKopi me-refund lewat API key: uang kembali ke Budi, invoice refunded, dua baris
	//    ledger satu reference, satu event refund.succeeded di outbox.
	first := flow.sendRefund(refundAPIPath(invoice), toko.apiKey, "r-1", body)
	flow.expect(first, http.StatusCreated, "1. refund through the API key")
	if first.Header().Get("Idempotent-Replayed") != "" {
		t.Error("1. first refund is marked as replayed")
	}
	if got := first.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("1. Cache-Control = %q, want no-store", got)
	}
	got := decode[flowRefund](t, first)
	wantReference := refundReference(toko, "r-1")
	if got.PaymentID != invoice || got.MerchantID != flow.merchantIDOf(toko) || got.Amount != "10000.00" ||
		got.Currency != "IDR" || got.Status != "succeeded" || got.FailureCode != nil ||
		got.Reason == nil || *got.Reason != "Barang rusak" || got.ReferenceID != wantReference ||
		!strings.HasSuffix(got.ProcessedAt, "Z") || uuid.Validate(got.RefundID) != nil {
		t.Errorf("1. refund = %+v, want a succeeded full refund of %s with reason %q and reference %s",
			got, invoice, "Barang rusak", wantReference)
	}
	flow.expectBalance(budi, "25000.00")
	flow.expectMerchantBalance(toko, "0.00")
	flow.expectInvoiceStatus(invoice, "refunded")
	flow.expectLedgerTypes(wantReference, "refund_in", "refund_out")
	flow.expectWebhookEvents(invoice, "payment.succeeded", "refund.succeeded")
	if page := decode[flowCheckout](t, flow.checkoutPage(budi.access, invoice)); page.Status != "refunded" || !page.PaidByMe {
		t.Errorf("1. checkout page = %+v, want refunded and paid by me", page)
	}

	// 2. Pemilik toko menekan refund di dashboard dengan key dan body yang sama: endpoint dan
	//    subjek sama, jadi Redis memutar ulang response pertama tanpa menjalankan handler.
	replay := flow.sendRefund(dashboardRefundPath(invoice), toko.access, "r-1", body)
	flow.expect(replay, http.StatusCreated, "2. same key through the dashboard")
	if replay.Header().Get("Idempotent-Replayed") != "true" {
		t.Error("2. same key through the other door is not marked as replayed")
	}
	if replay.Body.String() != first.Body.String() {
		t.Errorf("2. body = %s\nwant the first refund %s", replay.Body.String(), first.Body.String())
	}

	// 3. Redis lupa catatan r-1: handler jalan lagi, repository mengembalikan refund yang sama dari
	//    reference_id, tanpa baris baru dan tanpa event baru.
	flow.forgetRefundKey(toko, "r-1")
	again := flow.sendRefund(refundAPIPath(invoice), toko.apiKey, "r-1", body)
	flow.expect(again, http.StatusCreated, "3. retry after Redis lost the key")
	if again.Header().Get("Idempotent-Replayed") != "" {
		t.Error("3. response came from Redis, but the key was deleted")
	}
	if again.Body.String() != first.Body.String() {
		t.Errorf("3. body = %s\nwant the first refund %s", again.Body.String(), first.Body.String())
	}

	// 4. Key baru berarti niat baru: invoice sudah refunded, jadi 409. Jawaban itu tidak disimpan.
	for _, step := range []string{"4. new key", "4. new key again"} {
		rec := flow.sendRefund(dashboardRefundPath(invoice), toko.access, "r-2", "")
		flow.expectRejected(rec, http.StatusConflict, "PAYMENT_ALREADY_REFUNDED", step)
		if rec.Header().Get("Idempotent-Replayed") != "" {
			t.Errorf("%s: 409 was stored and replayed", step)
		}
	}

	flow.expectBalance(budi, "25000.00")
	flow.expectMerchantBalance(toko, "0.00")
	flow.expectRefundCount(invoice, 1)
	flow.expectLedgerTypes(wantReference, "refund_in", "refund_out")
	flow.expectWebhookEvents(invoice, "payment.succeeded", "refund.succeeded")
}

// Saldo merchant kurang bukan error: refund failed tercatat, dikirim sebagai webhook, dan disimpan
// Idempotency. Mencoba lagi setelah saldo cukup butuh key baru.
func TestRefundFlow_FailedThenRetried(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "25000.00")
	invoice := flow.paidInvoice(toko, budi, "10000.00")
	flow.setMerchantBalance(toko, "9999.99")

	// 1. Tanpa body: refund failed tanpa alasan, tidak ada uang yang berpindah, invoice tetap paid.
	first := flow.sendRefund(refundAPIPath(invoice), toko.apiKey, "r-1", "")
	flow.expect(first, http.StatusCreated, "1. refund with too little merchant balance")
	failed := decode[flowRefund](t, first)
	if failed.Status != "failed" || failed.FailureCode == nil || *failed.FailureCode != "insufficient_merchant_balance" ||
		failed.Reason != nil || failed.ReferenceID != refundReference(toko, "r-1") {
		t.Errorf("1. refund = %+v, want failed with insufficient_merchant_balance and no reason", failed)
	}
	flow.expectBalance(budi, "15000.00")
	flow.expectMerchantBalance(toko, "9999.99")
	flow.expectInvoiceStatus(invoice, "paid")
	flow.expectLedgerTypes(failed.ReferenceID)
	flow.expectWebhookEvents(invoice, "payment.succeeded", "refund.failed")

	// 2. Saldo sudah cukup, tetapi key sama dari dashboard: hasil failed yang tersimpan diputar ulang.
	flow.setMerchantBalance(toko, "10000.00")
	replay := flow.sendRefund(dashboardRefundPath(invoice), toko.access, "r-1", "")
	flow.expect(replay, http.StatusCreated, "2. same key after the balance is enough")
	if replay.Header().Get("Idempotent-Replayed") != "true" || replay.Body.String() != first.Body.String() {
		t.Errorf("2. replayed = %q, body = %s\nwant the stored failed refund %s",
			replay.Header().Get("Idempotent-Replayed"), replay.Body.String(), first.Body.String())
	}
	flow.expectMerchantBalance(toko, "10000.00")

	// 3. Key baru: refund baru yang berhasil, dengan refund_id dan reference sendiri.
	retry := flow.sendRefund(dashboardRefundPath(invoice), toko.access, "r-2", `{}`)
	flow.expect(retry, http.StatusCreated, "3. new key")
	succeeded := decode[flowRefund](t, retry)
	if succeeded.Status != "succeeded" || succeeded.FailureCode != nil || succeeded.RefundID == failed.RefundID ||
		succeeded.ReferenceID != refundReference(toko, "r-2") {
		t.Errorf("3. refund = %+v, want a new succeeded refund (failed one was %s)", succeeded, failed.RefundID)
	}

	flow.expectBalance(budi, "25000.00")
	flow.expectMerchantBalance(toko, "0.00")
	flow.expectInvoiceStatus(invoice, "refunded")
	flow.expectRefundCount(invoice, 2)
	flow.expectLedgerTypes(succeeded.ReferenceID, "refund_in", "refund_out")
	flow.expectWebhookEvents(invoice, "payment.succeeded", "refund.failed", "refund.succeeded")
}

func TestRefundFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	kedai := flow.merchant("kedai@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "25000.00")
	paid := flow.paidInvoice(toko, budi, "10000.00")
	pending := flow.invoice(toko, "5000.00")
	ofKedai := flow.paidInvoice(kedai, budi, "5000.00")

	// Kredensial: pintu API key hanya menerima API key, pintu dashboard hanya JWT merchant.
	rec := flow.sendRefund(refundAPIPath(paid), toko.access, "t-1", "")
	flow.expectRejected(rec, http.StatusUnauthorized, "UNAUTHORIZED", "access token at the API key door")
	rec = flow.sendRefund(dashboardRefundPath(paid), toko.apiKey, "t-2", "")
	flow.expectRejected(rec, http.StatusUnauthorized, "UNAUTHORIZED", "API key at the dashboard door")
	rec = flow.sendRefund(dashboardRefundPath(paid), budi.access, "b-1", "")
	flow.expectRejected(rec, http.StatusForbidden, "FORBIDDEN", "user token")
	rec = flow.sendRefund(refundAPIPath(paid), toko.apiKey, "", "")
	flow.expectRejected(rec, http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED", "without Idempotency-Key")

	// Input yang ditolak sebelum database disentuh.
	rec = flow.sendRefund(refundAPIPath(paid), toko.apiKey, "t-3", `{"reason":"`+strings.Repeat("é", 256)+`"}`)
	flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", "reason too long")
	rec = flow.sendRefund(refundAPIPath("not-a-uuid"), toko.apiKey, "t-4", "")
	flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", "malformed id")

	// Invoice yang tidak ada dan invoice toko lain dijawab sama (anti-IDOR).
	rec = flow.sendRefund(refundAPIPath(uuid.NewString()), toko.apiKey, "t-5", "")
	flow.expectRejected(rec, http.StatusNotFound, "PAYMENT_NOT_FOUND", "unknown invoice")
	rec = flow.sendRefund(refundAPIPath(ofKedai), toko.apiKey, "t-6", "")
	flow.expectRejected(rec, http.StatusNotFound, "PAYMENT_NOT_FOUND", "invoice of another merchant")

	// Belum dibayar: aturan bisnis (422), disimpan, jadi key yang sama menerima 422 yang sama.
	for _, step := range []string{"pending invoice", "pending invoice, same key"} {
		rec = flow.sendRefund(dashboardRefundPath(pending), toko.access, "t-7", "")
		flow.expectRejected(rec, http.StatusUnprocessableEntity, "PAYMENT_NOT_REFUNDABLE", step)
	}
	if rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Error("stored 422 is not marked as replayed")
	}

	// Akun dinonaktifkan: APIKeyAuth menolak di pintu, usecase menolak token JWT yang masih berlaku.
	flow.setActive(toko.userID, false)
	rec = flow.sendRefund(refundAPIPath(paid), toko.apiKey, "t-8", "")
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "disabled, API key door")
	rec = flow.sendRefund(dashboardRefundPath(paid), toko.access, "t-9", "")
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "disabled, dashboard door")
	flow.setActive(toko.userID, true)

	flow.expectBalance(budi, "10000.00")
	flow.expectMerchantBalance(toko, "10000.00")
	flow.expectMerchantBalance(kedai, "5000.00")
	flow.expectInvoiceStatus(paid, "paid")
	flow.expectInvoiceStatus(pending, "pending")
	flow.expectInvoiceStatus(ofKedai, "paid")
	var refunds int
	if err := flow.pool.QueryRow(t.Context(), "SELECT count(*) FROM refunds").Scan(&refunds); err != nil {
		t.Fatalf("count refunds: %v", err)
	}
	if refunds != 0 {
		t.Errorf("refunds = %d, want 0 after all rejections", refunds)
	}
}

func refundAPIPath(paymentID string) string { return "/api/v1/payments/" + paymentID + "/refund" }

func dashboardRefundPath(paymentID string) string {
	return "/api/v1/merchant/payments/" + paymentID + "/refund"
}

// paidInvoice membuat invoice merchant m lalu membayarnya sebagai p, dan mengembalikan ID-nya.
func (f authFlow) paidInvoice(m flowMerchant, p transferParty, amount string) string {
	f.t.Helper()
	id := f.invoice(m, amount)
	f.expect(f.pay(p, id, "pay-"+id), http.StatusCreated, "pay invoice")
	return id
}

// sendRefund mengirim refund dengan credential (API key atau access token). idempotencyKey kosong
// berarti header tidak dikirim, body kosong berarti tanpa body.
func (f authFlow) sendRefund(path, credential, idempotencyKey, body string) *httptest.ResponseRecorder {
	f.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// refundReference dan forgetRefundKey memakai helper transfer, yang hanya membaca user ID dari
// transferParty. Subjek idempotency merchant juga user ID-nya, di kedua pintu.
func refundReference(m flowMerchant, value string) string {
	return referenceFor(transferParty{userID: m.userID}, "refund-create", value)
}

func (f authFlow) forgetRefundKey(m flowMerchant, value string) {
	f.t.Helper()
	f.forgetIdempotencyKey(transferParty{userID: m.userID}, "refund-create", value)
}

func (f authFlow) setMerchantBalance(m flowMerchant, balance string) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), "UPDATE merchants SET balance = $1 WHERE user_id = $2", balance, m.userID); err != nil {
		f.t.Fatalf("set merchant balance: %v", err)
	}
}

// expectLedgerTypes membandingkan jenis baris ledger dengan reference_id tertentu, urut abjad.
// Tanpa want berarti tidak ada baris sama sekali.
func (f authFlow) expectLedgerTypes(referenceID string, want ...string) {
	f.t.Helper()
	f.expectStrings("SELECT type FROM transactions WHERE reference_id = $1 ORDER BY type", referenceID, want,
		"ledger types for "+referenceID)
}

// expectWebhookEvents membandingkan jenis event outbox untuk invoice, urut waktu dibuat.
func (f authFlow) expectWebhookEvents(paymentID string, want ...string) {
	f.t.Helper()
	f.expectStrings("SELECT event_type FROM webhook_logs WHERE payment_request_id = $1 ORDER BY id", paymentID, want,
		"webhook events for "+paymentID)
}

func (f authFlow) expectRefundCount(paymentID string, want int) {
	f.t.Helper()
	var got int
	if err := f.pool.QueryRow(f.t.Context(), "SELECT count(*) FROM refunds WHERE payment_request_id = $1", paymentID).Scan(&got); err != nil {
		f.t.Fatalf("count refunds: %v", err)
	}
	if got != want {
		f.t.Errorf("refunds of %s = %d, want %d", paymentID, got, want)
	}
}

func (f authFlow) expectStrings(query, arg string, want []string, what string) {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), query, arg)
	if err != nil {
		f.t.Fatalf("%s: %v", what, err)
	}
	defer rows.Close()
	got := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			f.t.Fatalf("%s: %v", what, err)
		}
		got = append(got, value)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("%s: %v", what, err)
	}
	if want == nil {
		want = []string{}
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("%s = %v, want %v", what, got, want)
	}
}
