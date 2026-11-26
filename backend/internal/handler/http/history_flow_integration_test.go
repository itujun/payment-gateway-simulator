//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

// Test di file ini membaca riwayat lewat HTTP setelah saldo benar-benar berpindah lewat endpoint
// top-up dan transfer, jadi baris ledger, reference_id, dan created_at semuanya buatan kode asli.

// flowTransaction dan flowPage dibaca lewat struct lokal, bukan DTO handler, supaya nama field
// yang berubah ketahuan.
type flowTransaction struct {
	ID           string `json:"id"`
	Type         string `json:"type"`
	Direction    string `json:"direction"`
	Amount       string `json:"amount"`
	BalanceAfter string `json:"balance_after"`
	Currency     string `json:"currency"`
	ReferenceID  string `json:"reference_id"`
	CreatedAt    string `json:"created_at"`
}

type flowPage struct {
	Data       []flowTransaction `json:"data"`
	NextCursor *string           `json:"next_cursor"`
}

func TestTransactionHistoryFlow(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	sari := flow.party("sari@example.com")
	flow.setBalance(sari, "10000.00")

	// Empat kejadian berurutan di wallet Budi, semuanya lewat endpoint asli.
	flow.expect(flow.sendTopup(budi, "h-1", `{"amount":"100000"}`), http.StatusCreated, "topup 1")
	flow.expect(flow.sendTransfer(budi, "h-2", `{"to_wallet_id":"`+sari.walletID+`","amount":"25000.50"}`), http.StatusCreated, "transfer to Sari")
	flow.expect(flow.sendTopup(budi, "h-3", `{"amount":"50000"}`), http.StatusCreated, "topup 2")
	flow.expect(flow.sendTransfer(sari, "h-4", `{"to_wallet_id":"`+budi.walletID+`","amount":"5000"}`), http.StatusCreated, "transfer from Sari")

	// 1. Riwayat lengkap, terbaru dulu, dengan arah dan saldo setelah tiap baris.
	rec := flow.history(budi, nil)
	flow.expect(rec, http.StatusOK, "full history")
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	all := decode[flowPage](t, rec)
	want := []flowTransaction{
		{Type: "transfer_in", Direction: "credit", Amount: "5000.00", BalanceAfter: "129999.50", ReferenceID: referenceFor(sari, "wallet-transfer", "h-4")},
		{Type: "topup_simulated", Direction: "credit", Amount: "50000.00", BalanceAfter: "124999.50", ReferenceID: referenceFor(budi, "wallet-topup-simulated", "h-3")},
		{Type: "transfer_out", Direction: "debit", Amount: "25000.50", BalanceAfter: "74999.50", ReferenceID: referenceFor(budi, "wallet-transfer", "h-2")},
		{Type: "topup_simulated", Direction: "credit", Amount: "100000.00", BalanceAfter: "100000.00", ReferenceID: referenceFor(budi, "wallet-topup-simulated", "h-1")},
	}
	if len(all.Data) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(all.Data), len(want), all.Data)
	}
	for i, w := range want {
		g := all.Data[i]
		if g.Type != w.Type || g.Direction != w.Direction || g.Amount != w.Amount || g.BalanceAfter != w.BalanceAfter ||
			g.ReferenceID != w.ReferenceID || g.Currency != "IDR" || g.ID == "" || !isUTC(g.CreatedAt) {
			t.Errorf("entry %d = %+v, want %+v in IDR with a UTC created_at", i, g, w)
		}
	}
	if all.NextCursor != nil {
		t.Errorf("next_cursor = %q, want null on the only page", *all.NextCursor)
	}

	// 2. Satu baris per halaman, mengikuti next_cursor sampai null: urutan sama, tanpa dobel.
	var paged []string
	query := url.Values{"limit": {"1"}}
	for page := 1; ; page++ {
		rec := flow.history(budi, query)
		flow.expect(rec, http.StatusOK, "page")
		p := decode[flowPage](t, rec)
		for _, e := range p.Data {
			paged = append(paged, e.ID)
		}
		if p.NextCursor == nil {
			break
		}
		if page > len(want) {
			t.Fatalf("still got a next_cursor after %d pages", page)
		}
		query.Set("cursor", *p.NextCursor)
	}
	if allIDs := idsOf(all.Data); !slices.Equal(paged, allIDs) {
		t.Errorf("paged IDs = %v, want %v", paged, allIDs)
	}

	// 3. Beberapa jenis sekaligus: hanya transfer, masuk maupun keluar.
	transfers := decode[flowPage](t, flow.history(budi, url.Values{"type": {"transfer_in", "transfer_out"}}))
	if got := idsOf(transfers.Data); !slices.Equal(got, []string{all.Data[0].ID, all.Data[2].ID}) {
		t.Errorf("transfer IDs = %v, want the two transfers", got)
	}

	// 4. Rentang waktu [from, to): from ikut, to tidak. url.Values meng-encode "+" menjadi %2B.
	pivot := all.Data[2].CreatedAt // transfer_out
	since := decode[flowPage](t, flow.history(budi, url.Values{"from": {pivot}}))
	if got := idsOf(since.Data); !slices.Equal(got, idsOf(all.Data[:3])) {
		t.Errorf("from=%s IDs = %v, want the three newest", pivot, got)
	}
	before := decode[flowPage](t, flow.history(budi, url.Values{"to": {pivot}}))
	if got := idsOf(before.Data); !slices.Equal(got, idsOf(all.Data[3:])) {
		t.Errorf("to=%s IDs = %v, want only the oldest", pivot, got)
	}

	// 5. Riwayat Sari hanya berisi baris wallet Sari, walau transfernya sama.
	sariPage := decode[flowPage](t, flow.history(sari, nil))
	if len(sariPage.Data) != 2 || sariPage.Data[0].Type != "transfer_out" || sariPage.Data[1].Type != "transfer_in" {
		t.Errorf("Sari's history = %+v, want her transfer_out then transfer_in", sariPage.Data)
	}
	for _, e := range sariPage.Data {
		if slices.Contains(idsOf(all.Data), e.ID) {
			t.Errorf("Sari's history contains Budi's entry %s", e.ID)
		}
	}
}

// Setiap filter yang salah ditolak 400 VALIDATION_ERROR, termasuk "+" yang tidak di-encode.
func TestTransactionHistoryFlow_RejectsInvalidQuery(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")

	tests := map[string]string{
		"unknown type":      "type=transfer",
		"raw plus in from":  "from=2026-11-01T00:00:00+07:00",
		"date without time": "from=2026-11-01",
		"from after to":     "from=2026-12-01T00:00:00Z&to=2026-11-01T00:00:00Z",
		"limit zero":        "limit=0",
		"limit too big":     "limit=101",
		"broken cursor":     "cursor=xyz",
	}
	for name, raw := range tests {
		rec := flow.send(call{method: http.MethodGet, path: "/api/v1/wallet/transactions?" + raw, accessToken: budi.access})
		flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", name)
	}
	// Tanda + yang di-encode diterima.
	rec := flow.send(call{method: http.MethodGet, path: "/api/v1/wallet/transactions?from=2026-11-01T00:00:00%2B07:00", accessToken: budi.access})
	flow.expect(rec, http.StatusOK, "encoded plus in from")
}

// Akun nonaktif dan merchant ditolak sebelum riwayat dibaca.
func TestTransactionHistoryFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	if _, err := flow.pool.Exec(t.Context(), "UPDATE users SET is_active = false WHERE id = $1", budi.userID); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	flow.expectRejected(flow.history(budi, nil), http.StatusForbidden, "ACCOUNT_DISABLED", "disabled account")

	rec := flow.send(call{method: http.MethodPost, path: "/api/v1/auth/register/merchant", body: map[string]string{
		"email": "toko@example.com", "password": flowPassword, "business_name": "TokoKopi",
	}})
	flow.expect(rec, http.StatusCreated, "register merchant")
	merchant := flow.login("toko@example.com")
	rec = flow.send(call{method: http.MethodGet, path: "/api/v1/wallet/transactions", accessToken: merchant.access})
	flow.expectRejected(rec, http.StatusForbidden, "FORBIDDEN", "merchant history")
}

// history memanggil GET /wallet/transactions milik p. query nil berarti tanpa filter.
func (f authFlow) history(p transferParty, query url.Values) *httptest.ResponseRecorder {
	path := "/api/v1/wallet/transactions"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return f.send(call{method: http.MethodGet, path: path, accessToken: p.access})
}

func idsOf(entries []flowTransaction) []string {
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	return ids
}

// isUTC melaporkan apakah timestamp JSON ditulis dalam UTC (berakhiran Z).
func isUTC(ts string) bool {
	return len(ts) > 0 && ts[len(ts)-1] == 'Z'
}
