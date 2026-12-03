//go:build integration

package httphandler

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
)

// Test di file ini membaca outbox webhook lewat panel admin setelah event ditulis checkout asli. Worker
// pengiriman tidak berjalan di test alur, jadi event tetap pending; event yang "menyerah" ditandai
// failed langsung di database, seperti hasil worker setelah percobaan terakhir.

const adminWebhooksFlowPath = "/api/v1/admin/webhooks"

// flowAdminWebhook dibaca lewat struct lokal, bukan DTO handler, supaya nama field yang berubah ketahuan.
type flowAdminWebhook struct {
	ID                 string  `json:"id"`
	MerchantID         string  `json:"merchant_id"`
	MerchantName       string  `json:"merchant_name"`
	PaymentID          string  `json:"payment_id"`
	EventType          string  `json:"event_type"`
	TargetURL          string  `json:"target_url"`
	Status             string  `json:"status"`
	AttemptCount       int     `json:"attempt_count"`
	NextRetryAt        *string `json:"next_retry_at"`
	ResponseStatusCode *int    `json:"response_status_code"`
	LastError          *string `json:"last_error"`
}

type flowAdminWebhookPage struct {
	Data       []flowAdminWebhook `json:"data"`
	NextCursor *string            `json:"next_cursor"`
}

// adminWebhooks memanggil daftar webhook admin dan mewajibkan 200 + no-store.
func (f authFlow) adminWebhooks(accessToken string, query url.Values, step string) flowAdminWebhookPage {
	f.t.Helper()
	path := adminWebhooksFlowPath
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	rec := f.send(call{method: http.MethodGet, path: path, accessToken: accessToken})
	f.expect(rec, http.StatusOK, step)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Errorf("%s: Cache-Control = %q, want no-store", step, got)
	}
	return decode[flowAdminWebhookPage](f.t, rec)
}

// webhookPayments mengembalikan payment_id setiap event, urut seperti di halaman.
func webhookPayments(page flowAdminWebhookPage) []string {
	var out []string
	for _, w := range page.Data {
		out = append(out, w.PaymentID)
	}
	return out
}

func TestAdminWebhooksFlow(t *testing.T) {
	flow := newAuthFlow(t)
	admin := flow.adminSession("admin@paywaysim.id")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "100000.00")
	toko := flow.merchant("toko@example.com")
	kedai := flow.merchant("kedai@example.com")
	tokoID, kedaiID := flow.merchantID(toko), flow.merchantID(kedai)

	// Tiga pembayaran berurutan lewat endpoint asli: setiap checkout menulis satu payment.succeeded.
	first := flow.invoice(toko, "10000")
	flow.expect(flow.pay(budi, first, "w-1"), http.StatusCreated, "pay first")
	second := flow.invoice(kedai, "20000")
	flow.expect(flow.pay(budi, second, "w-2"), http.StatusCreated, "pay second")
	third := flow.invoice(toko, "30000")
	flow.expect(flow.pay(budi, third, "w-3"), http.StatusCreated, "pay third")
	// Event invoice kedua menyerah setelah lima percobaan.
	if _, err := flow.pool.Exec(t.Context(), `
		UPDATE webhook_logs SET status = 'failed', next_retry_at = NULL, attempt_count = 5,
			response_status_code = 500, last_error = 'merchant answered HTTP 500'
		WHERE payment_request_id = $1`, second); err != nil {
		t.Fatalf("mark failed: %v", err)
	}

	// 1. Semua event, terbaru dulu, beserta merchant tujuan dan keadaan pengirimannya.
	all := flow.adminWebhooks(admin.access, nil, "1. all")
	if got := webhookPayments(all); !slices.Equal(got, []string{third, second, first}) || all.NextCursor != nil {
		t.Fatalf("1. events = %v (next %v), want %v on one page", got, all.NextCursor, []string{third, second, first})
	}
	newest, failed := all.Data[0], all.Data[1]
	if newest.MerchantID != tokoID || newest.MerchantName != "TokoKopi" || newest.EventType != "payment.succeeded" ||
		newest.Status != "pending" || newest.AttemptCount != 0 || newest.NextRetryAt == nil ||
		newest.TargetURL != "https://toko.example/webhook" || newest.ResponseStatusCode != nil || newest.LastError != nil {
		t.Errorf("1. newest event = %+v, want a pending payment.succeeded to TokoKopi", newest)
	}
	if failed.MerchantID != kedaiID || failed.Status != "failed" || failed.AttemptCount != 5 || failed.NextRetryAt != nil ||
		failed.ResponseStatusCode == nil || *failed.ResponseStatusCode != 500 ||
		failed.LastError == nil || *failed.LastError != "merchant answered HTTP 500" {
		t.Errorf("1. failed event = %+v, want kedai's event that gave up after 5 attempts", failed)
	}

	// 2. Filter status dan merchant.
	if got := webhookPayments(flow.adminWebhooks(admin.access, url.Values{"status": {"failed"}}, "2. failed")); !slices.Equal(got, []string{second}) {
		t.Errorf("2. failed events = %v, want only %s", got, second)
	}
	if got := webhookPayments(flow.adminWebhooks(admin.access, url.Values{"merchant_id": {tokoID}}, "2. toko")); !slices.Equal(got, []string{third, first}) {
		t.Errorf("2. toko events = %v, want %v", got, []string{third, first})
	}
	both := url.Values{"merchant_id": {tokoID}, "status": {"failed"}}
	if got := flow.adminWebhooks(admin.access, both, "2. toko failed"); len(got.Data) != 0 {
		t.Errorf("2. toko failed events = %v, want none", webhookPayments(got))
	}

	// 3. Satu event per halaman lewat next_cursor sampai null: urutan sama tanpa dobel.
	var paged []string
	query := url.Values{"limit": {"1"}}
	for range 5 {
		p := flow.adminWebhooks(admin.access, query, "3. page")
		paged = append(paged, webhookPayments(p)...)
		if p.NextCursor == nil {
			break
		}
		query.Set("cursor", *p.NextCursor)
	}
	if want := webhookPayments(all); !slices.Equal(paged, want) {
		t.Errorf("3. paged = %v, want %v", paged, want)
	}
}

func TestAdminWebhooksFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	admin := flow.adminSession("admin@paywaysim.id")
	budi := flow.party("budi@example.com")
	toko := flow.merchant("toko@example.com")

	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminWebhooksFlowPath}), http.StatusUnauthorized, "UNAUTHORIZED", "no token")
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminWebhooksFlowPath, accessToken: budi.access}),
		http.StatusForbidden, "FORBIDDEN", "user token")
	// Merchant melihat status webhook-nya sendiri lewat daftar invoice, bukan panel admin.
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminWebhooksFlowPath, accessToken: toko.access}),
		http.StatusForbidden, "FORBIDDEN", "merchant token")

	for name, query := range map[string]url.Values{
		"unknown status":      {"status": {"sent"}},
		"merchant not a uuid": {"merchant_id": {"toko"}},
		"limit too big":       {"limit": {"101"}},
		"broken cursor":       {"cursor": {"bukan-cursor"}},
	} {
		rec := flow.send(call{method: http.MethodGet, path: adminWebhooksFlowPath + "?" + query.Encode(), accessToken: admin.access})
		flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", name)
	}

	// Akun admin dibaca ulang di setiap request, sama dengan daftar admin lain.
	flow.setActive(admin.user.ID, false)
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminWebhooksFlowPath, accessToken: admin.access}),
		http.StatusForbidden, "ACCOUNT_DISABLED", "disabled admin")
}
