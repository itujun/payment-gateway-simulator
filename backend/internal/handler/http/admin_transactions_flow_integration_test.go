//go:build integration

package httphandler

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
)

// Test di file ini membaca ledger lewat panel admin setelah saldo berpindah lewat endpoint asli
// (top-up simulasi, transfer, bayar invoice), jadi semua baris dan pemiliknya buatan kode asli.

const adminTransactionsFlowPath = "/api/v1/admin/transactions"

// flowAdminTransaction dibaca lewat struct lokal, bukan DTO handler, supaya nama field yang
// berubah ketahuan.
type flowAdminTransaction struct {
	Type         string  `json:"type"`
	Direction    string  `json:"direction"`
	Amount       string  `json:"amount"`
	BalanceAfter string  `json:"balance_after"`
	PaymentID    *string `json:"payment_id"`
	Owner        struct {
		Kind  string `json:"kind"`
		ID    string `json:"id"`
		Email string `json:"email"`
	} `json:"owner"`
}

type flowAdminTransactionPage struct {
	Data       []flowAdminTransaction `json:"data"`
	NextCursor *string                `json:"next_cursor"`
}

// adminTransactions memanggil daftar transaksi admin dan mewajibkan 200 + no-store.
func (f authFlow) adminTransactions(accessToken string, query url.Values, step string) flowAdminTransactionPage {
	f.t.Helper()
	path := adminTransactionsFlowPath
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	rec := f.send(call{method: http.MethodGet, path: path, accessToken: accessToken})
	f.expect(rec, http.StatusOK, step)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Errorf("%s: Cache-Control = %q, want no-store", step, got)
	}
	return decode[flowAdminTransactionPage](f.t, rec)
}

// merchantID membaca ID merchant milik akun m langsung di database (flowMerchant hanya menyimpan
// user ID, sedangkan filter dan owner.id memakai ID merchant).
func (f authFlow) merchantID(m flowMerchant) string {
	f.t.Helper()
	var id string
	if err := f.pool.QueryRow(f.t.Context(), "SELECT id::text FROM merchants WHERE user_id = $1", m.userID).Scan(&id); err != nil {
		f.t.Fatalf("merchant id: %v", err)
	}
	return id
}

// ledgerLine meringkas satu baris supaya urutan dan isi bisa dibandingkan sekaligus.
func ledgerLine(t flowAdminTransaction) string {
	return t.Type + " " + t.Direction + " " + t.Amount + " -> " + t.BalanceAfter + " " + t.Owner.Kind + ":" + t.Owner.Email
}

func ledgerLines(page flowAdminTransactionPage) []string {
	var out []string
	for _, t := range page.Data {
		out = append(out, ledgerLine(t))
	}
	return out
}

func TestAdminTransactionsFlow(t *testing.T) {
	flow := newAuthFlow(t)
	admin := flow.adminSession("admin@paywaysim.id")
	budi := flow.party("budi@example.com")
	sari := flow.party("sari@example.com")
	toko := flow.merchant("toko@example.com")
	tokoID := flow.merchantID(toko)

	// Tiga kejadian berurutan, semuanya lewat endpoint asli.
	flow.expect(flow.sendTopup(budi, "a-1", `{"amount":"100000"}`), http.StatusCreated, "topup")
	flow.expect(flow.sendTransfer(budi, "a-2", `{"to_wallet_id":"`+sari.walletID+`","amount":"25000.50"}`), http.StatusCreated, "transfer")
	invoice := flow.invoice(toko, "10000")
	flow.expect(flow.pay(budi, invoice, "a-3"), http.StatusCreated, "pay invoice")

	// 1. Seluruh ledger, terbaru dulu, dengan pemilik tiap baris. Pasangan baris satu kejadian
	// ditulis di satu transaction (created_at sama), jadi urutan di dalam pasangan mengikuti id
	// dan tidak dibandingkan di sini.
	all := flow.adminTransactions(admin.access, nil, "1. all")
	got := ledgerLines(all)
	if len(got) != 5 || all.NextCursor != nil {
		t.Fatalf("1. ledger = %v (next %v), want 5 rows on one page", got, all.NextCursor)
	}
	wantPairs := [][]string{
		{"payment_in credit 10000.00 -> 10000.00 merchant:toko@example.com", "payment_out debit 10000.00 -> 64999.50 wallet:budi@example.com"},
		{"transfer_in credit 25000.50 -> 25000.50 wallet:sari@example.com", "transfer_out debit 25000.50 -> 74999.50 wallet:budi@example.com"},
	}
	for i, pair := range wantPairs {
		rows := slices.Sorted(slices.Values(got[2*i : 2*i+2]))
		if !slices.Equal(rows, pair) {
			t.Errorf("1. rows %d-%d = %v, want %v", 2*i, 2*i+1, rows, pair)
		}
	}
	if want := "topup_simulated credit 100000.00 -> 100000.00 wallet:budi@example.com"; got[4] != want {
		t.Errorf("1. oldest row = %q, want %q", got[4], want)
	}
	// Baris invoice menunjuk invoice yang dibayar; owner.id = ID wallet/merchant, bukan ID akun.
	for _, row := range all.Data {
		isPayment := row.Type == "payment_in" || row.Type == "payment_out"
		if isPayment != (row.PaymentID != nil) || isPayment && *row.PaymentID != invoice {
			t.Errorf("1. %s payment_id = %v, want %s only for payment rows", row.Type, row.PaymentID, invoice)
		}
		if row.Owner.Email == "toko@example.com" && row.Owner.ID != tokoID {
			t.Errorf("1. toko owner id = %s, want merchant %s", row.Owner.ID, tokoID)
		}
		if row.Owner.Email == "sari@example.com" && row.Owner.ID != sari.walletID {
			t.Errorf("1. sari owner id = %s, want wallet %s", row.Owner.ID, sari.walletID)
		}
	}

	// 2. Filter satu pemilik dan jenis.
	budiRows := flow.adminTransactions(admin.access, url.Values{"wallet_id": {budi.walletID}}, "2. budi")
	for _, row := range budiRows.Data {
		if row.Owner.ID != budi.walletID {
			t.Errorf("2. wallet filter returned %s", ledgerLine(row))
		}
	}
	if len(budiRows.Data) != 3 {
		t.Errorf("2. budi rows = %v, want 3", ledgerLines(budiRows))
	}
	tokoRows := flow.adminTransactions(admin.access, url.Values{"merchant_id": {tokoID}}, "2. toko")
	if got := ledgerLines(tokoRows); !slices.Equal(got, []string{wantPairs[0][0]}) {
		t.Errorf("2. toko rows = %v, want only payment_in", got)
	}
	transfers := flow.adminTransactions(admin.access, url.Values{"type": {"transfer_in", "transfer_out"}}, "2. transfers")
	if len(transfers.Data) != 2 {
		t.Errorf("2. transfer rows = %v, want both sides of the transfer", ledgerLines(transfers))
	}

	// 3. Tiga baris per halaman lewat next_cursor sampai null: batas halaman pertama memotong pasangan
	// transfer (created_at sama), dan urutannya tetap sama tanpa dobel.
	var paged []string
	query := url.Values{"limit": {"3"}}
	for page := 1; page <= 5; page++ {
		p := flow.adminTransactions(admin.access, query, "3. page")
		paged = append(paged, ledgerLines(p)...)
		if p.NextCursor == nil {
			break
		}
		query.Set("cursor", *p.NextCursor)
	}
	if !slices.Equal(paged, got) {
		t.Errorf("3. paged = %v, want %v", paged, got)
	}
}

func TestAdminTransactionsFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	admin := flow.adminSession("admin@paywaysim.id")
	budi := flow.party("budi@example.com")

	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminTransactionsFlowPath}), http.StatusUnauthorized, "UNAUTHORIZED", "no token")
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminTransactionsFlowPath, accessToken: budi.access}),
		http.StatusForbidden, "FORBIDDEN", "user token")

	for name, query := range map[string]url.Values{
		"unknown type":      {"type": {"transfer"}},
		"wallet not a uuid": {"wallet_id": {"budi"}},
		"both owners":       {"wallet_id": {budi.walletID}, "merchant_id": {budi.walletID}},
		// "+" mentah di zona waktu terbaca spasi; client wajib mengirim %2B.
		"raw plus in time": {"from": {"2026-12-01T00:00:00 07:00"}},
		"limit too big":    {"limit": {"101"}},
	} {
		rec := flow.send(call{method: http.MethodGet, path: adminTransactionsFlowPath + "?" + query.Encode(), accessToken: admin.access})
		flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", name)
	}

	// Akun admin dibaca ulang di setiap request, sama dengan daftar akun.
	flow.setActive(admin.user.ID, false)
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminTransactionsFlowPath, accessToken: admin.access}),
		http.StatusForbidden, "ACCOUNT_DISABLED", "disabled admin")
}
