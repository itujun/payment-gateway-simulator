//go:build integration

package httphandler

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Test di file ini membaca riwayat refund dashboard merchant lewat GET /api/v1/merchant/refunds, dari
// request HTTP sampai PostgreSQL asli. Yang dibuktikan: refund succeeded dan failed sama-sama tampil
// dengan isi yang sama dengan response saat dibuat, hanya refund milik pemanggil, urutan terbaru dulu,
// cursor membawa ke halaman berikutnya tanpa baris ganda, dan deskripsi invoice ikut terbaca.

// flowMerchantRefund dan flowMerchantRefundPage dibaca lewat struct lokal, supaya nama field yang
// berubah ketahuan. Isi refund dibandingkan dengan flowRefund dari response create.
type flowMerchantRefund struct {
	flowRefund
	PaymentDescription *string `json:"payment_description"`
}

type flowMerchantRefundPage struct {
	Data       []flowMerchantRefund `json:"data"`
	NextCursor *string              `json:"next_cursor"`
}

func TestMerchantRefundsFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	kedai := flow.merchant("kedai@example.com")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "50000.00")

	// A: invoice berdeskripsi, refund berhasil dengan alasan lewat Payment API.
	rec := flow.sendPayment(paymentAPIPath, toko.apiKey, uuid.NewString(),
		`{"amount":"10000.00","description":"Kopi susu 2 gelas","callback_url":"https://toko.example/webhook","expires_in":900}`)
	flow.expect(rec, http.StatusCreated, "create invoice A")
	invoiceA := decode[flowPayment](t, rec).PaymentID
	flow.expect(flow.pay(budi, invoiceA, "pay-a"), http.StatusCreated, "pay invoice A")
	succeededA := flow.refund(refundAPIPath(invoiceA), toko.apiKey, "r-a", `{"reason":"Barang rusak"}`)

	// B: refund pertama gagal karena saldo TokoKopi kurang, lalu dicoba lagi dari dashboard dan berhasil.
	invoiceB := flow.paidInvoice(toko, budi, "5000.00")
	flow.setMerchantBalance(toko, "4999.99")
	failedB := flow.refund(dashboardRefundPath(invoiceB), toko.access, "r-b1", "")
	if failedB.Status != "failed" {
		t.Fatalf("refund B1 = %+v, want failed", failedB)
	}
	flow.setMerchantBalance(toko, "5000.00")
	succeededB := flow.refund(dashboardRefundPath(invoiceB), toko.access, "r-b2", "")

	// Refund toko lain tidak boleh ikut.
	other := flow.paidInvoice(kedai, budi, "1000.00")
	flow.refund(refundAPIPath(other), kedai.apiKey, "r-k", "")

	// Halaman 1 (limit 2): yang terbaru dulu, refund failed ikut di antaranya.
	first := flow.merchantRefunds(toko, url.Values{"limit": {"2"}}, "page 1")
	expectRefunds(t, first, "page 1", succeededB, failedB)
	if first.NextCursor == nil {
		t.Fatal("page 1: next_cursor = null, want a cursor")
	}
	// Halaman 2 lewat cursor: sisa refund, tanpa yang sudah tampil, lalu halaman terakhir.
	second := flow.merchantRefunds(toko, url.Values{"limit": {"2"}, "cursor": {*first.NextCursor}}, "page 2")
	expectRefunds(t, second, "page 2", succeededA)
	if second.NextCursor != nil {
		t.Errorf("page 2: next_cursor = %q, want null on the last page", *second.NextCursor)
	}

	if d := second.Data[0].PaymentDescription; d == nil || *d != "Kopi susu 2 gelas" {
		t.Errorf("refund A payment_description = %v, want the invoice description", d)
	}
	if d := first.Data[0].PaymentDescription; d != nil {
		t.Errorf("refund B payment_description = %q, want null for an invoice without description", *d)
	}
	if p := first.Data[1]; p.FailureCode == nil || *p.FailureCode != "insufficient_merchant_balance" {
		t.Errorf("failed refund = %+v, want failure_code insufficient_merchant_balance", p.flowRefund)
	}

	// Merchant lain hanya melihat refund-nya sendiri.
	if page := flow.merchantRefunds(kedai, nil, "kedai"); len(page.Data) != 1 || page.Data[0].PaymentID != other {
		t.Errorf("kedai sees %+v, want only its own refund", page.Data)
	}
}

func TestMerchantRefundsFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")

	for _, tt := range []struct {
		name, credential, query string
		status                  int
		code                    string
	}{
		{"limit zero", toko.access, "?limit=0", http.StatusBadRequest, "VALIDATION_ERROR"},
		{"broken cursor", toko.access, "?cursor=" + uuid.NewString(), http.StatusBadRequest, "VALIDATION_ERROR"},
		// Riwayat hanya di dashboard: API key bukan access token.
		{"api key", toko.apiKey, "", http.StatusUnauthorized, "UNAUTHORIZED"},
		{"user token", budi.access, "", http.StatusForbidden, "FORBIDDEN"},
	} {
		rec := flow.send(call{method: http.MethodGet, path: merchantRefundsPath + tt.query, accessToken: tt.credential})
		flow.expectRejected(rec, tt.status, tt.code, tt.name)
	}

	flow.setActive(toko.userID, false)
	rec := flow.send(call{method: http.MethodGet, path: merchantRefundsPath, accessToken: toko.access})
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "disabled account")
}

// refund mengirim refund, mewajibkan 201, dan mengembalikan refund yang tercatat.
func (f authFlow) refund(path, credential, idempotencyKey, body string) flowRefund {
	f.t.Helper()
	rec := f.sendRefund(path, credential, idempotencyKey, body)
	f.expect(rec, http.StatusCreated, "refund "+idempotencyKey)
	return decode[flowRefund](f.t, rec)
}

// merchantRefunds membaca satu halaman riwayat refund dan mewajibkan 200 + no-store.
func (f authFlow) merchantRefunds(m flowMerchant, query url.Values, step string) flowMerchantRefundPage {
	f.t.Helper()
	path := merchantRefundsPath
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	rec := f.send(call{method: http.MethodGet, path: path, accessToken: m.access})
	f.expect(rec, http.StatusOK, step)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Errorf("%s: Cache-Control = %q, want no-store", step, got)
	}
	return decode[flowMerchantRefundPage](f.t, rec)
}

// expectRefunds mewajibkan isi halaman sama persis dengan response create refund, sesuai urutan.
func expectRefunds(t *testing.T, page flowMerchantRefundPage, step string, want ...flowRefund) {
	t.Helper()
	got := make([]string, len(page.Data))
	for i, r := range page.Data {
		got[i] = r.RefundID
	}
	wantIDs := make([]string, len(want))
	for i, r := range want {
		wantIDs[i] = r.RefundID
	}
	if strings.Join(got, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("%s: refunds = %v, want %v", step, got, wantIDs)
	}
	for i, r := range page.Data {
		// DeepEqual membandingkan isi pointer (failure_code, reason), bukan alamatnya.
		if !reflect.DeepEqual(r.flowRefund, want[i]) {
			t.Errorf("%s: refund %d = %+v\nwant the created refund %+v", step, i, r.flowRefund, want[i])
		}
	}
}
