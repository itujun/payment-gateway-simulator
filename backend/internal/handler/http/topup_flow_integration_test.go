//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Test di file ini menjalankan top-up simulasi dari request HTTP sampai Redis (catatan
// idempotency) dan PostgreSQL (saldo dan ledger) asli. Yang dibuktikan: setiap Idempotency-Key
// menambah saldo paling banyak sekali, dan aturan nominal menolak tanpa menyentuh ledger.

// endpointTopup ditulis sebagai teks, bukan konstanta router, supaya salah ketik di router ketahuan.
const endpointTopup = "wallet-topup-simulated"

// flowTopup dibaca lewat struct lokal, bukan simulatedTopupResponse, supaya nama field yang berubah ketahuan.
type flowTopup struct {
	ReferenceID  string `json:"reference_id"`
	WalletID     string `json:"wallet_id"`
	Amount       string `json:"amount"`
	BalanceAfter string `json:"balance_after"`
	Currency     string `json:"currency"`
	CreatedAt    string `json:"created_at"`
}

func TestSimulatedTopupFlow(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")

	// 1. Top-up pertama: saldo bertambah, satu baris ledger topup_simulated.
	first := flow.sendTopup(budi, "topup-1", `{"amount":"50000"}`)
	flow.expect(first, http.StatusCreated, "first topup")
	if first.Header().Get("Idempotent-Replayed") != "" {
		t.Error("first topup is marked as replayed")
	}
	receipt := decode[flowTopup](t, first)
	wantReference := referenceFor(budi, endpointTopup, "topup-1")
	if receipt.ReferenceID != wantReference || receipt.WalletID != budi.walletID ||
		receipt.Amount != "50000.00" || receipt.BalanceAfter != "50000.00" || receipt.Currency != "IDR" {
		t.Errorf("receipt = %+v, want reference %s, wallet %s, 50000.00, balance_after 50000.00 IDR",
			receipt, wantReference, budi.walletID)
	}
	if !strings.HasSuffix(receipt.CreatedAt, "Z") {
		t.Errorf("created_at = %q, want UTC (suffix Z)", receipt.CreatedAt)
	}
	flow.expectBalance(budi, "50000.00")
	flow.expectLedgerType(wantReference, "topup_simulated")

	// 2. Retry dengan key sama; spasi berbeda tetap request yang sama.
	retry := flow.sendTopup(budi, "topup-1", `{ "amount" : "50000" }`)
	flow.expect(retry, http.StatusCreated, "retry")
	if retry.Header().Get("Idempotent-Replayed") != "true" {
		t.Error("retry is not marked as replayed")
	}
	if retry.Body.String() != first.Body.String() {
		t.Errorf("retry body = %s, want the first response %s", retry.Body.String(), first.Body.String())
	}
	flow.expectBalance(budi, "50000.00")
	flow.expectLedgerRows(wantReference, 1)

	// 3. Key sama dengan nominal lain ditolak tanpa menambah saldo.
	rec := flow.sendTopup(budi, "topup-1", `{"amount":"75000"}`)
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "reused key")
	flow.expectBalance(budi, "50000.00")

	// 4. Di bawah minimal: 400 tidak disimpan, jadi key yang sama boleh dipakai lagi setelah
	// nominal dibetulkan.
	rec = flow.sendTopup(budi, "topup-2", `{"amount":"9999"}`)
	flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", "below minimum")
	flow.expectLedgerRows(referenceFor(budi, endpointTopup, "topup-2"), 0)
	rec = flow.sendTopup(budi, "topup-2", `{"amount":"10000"}`)
	flow.expect(rec, http.StatusCreated, "fixed amount with the same key")
	flow.expectBalance(budi, "60000.00")

	// 5. Bukan rupiah utuh dan di atas maksimal: ditolak tanpa baris ledger.
	for key, body := range map[string]string{
		"topup-3": `{"amount":"10000.50"}`,
		"topup-4": `{"amount":"10000001"}`,
	} {
		rec = flow.sendTopup(budi, key, body)
		flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", body)
		flow.expectLedgerRows(referenceFor(budi, endpointTopup, key), 0)
	}
	flow.expectBalance(budi, "60000.00")

	// 6. Saldo hasil top-up bisa langsung dipakai transfer.
	sari := flow.party("sari@example.com")
	rec = flow.sendTransfer(budi, "budi-1", `{"to_wallet_id":"`+sari.walletID+`","amount":"60000.00"}`)
	flow.expect(rec, http.StatusCreated, "transfer the topped-up balance")
	flow.expectBalances(budi, "0.00", sari, "60000.00")
}

// Request kembar bersamaan hanya boleh menambah saldo sekali.
func TestSimulatedTopupFlow_ConcurrentSameKey(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")

	recs := sendTogether(10, func() *httptest.ResponseRecorder {
		return flow.sendTopup(budi, "topup-twin", `{"amount":"10000"}`)
	})
	expectProcessedOnce(t, recs)
	flow.expectBalance(budi, "10000.00")
	flow.expectLedgerRows(referenceFor(budi, endpointTopup, "topup-twin"), 1)
}

// Catatan Redis bisa hilang. reference_id di ledger tetap mencegah saldo bertambah dua kali
// untuk key yang sama.
func TestSimulatedTopupFlow_LedgerBackstop(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")

	first := flow.sendTopup(budi, "topup-1", `{"amount":"30000"}`)
	flow.expect(first, http.StatusCreated, "first topup")

	// 1. Redis lupa, isi sama: handler jalan lagi, repository mengembalikan top-up lama.
	flow.forgetIdempotencyKey(budi, endpointTopup, "topup-1")
	rec := flow.sendTopup(budi, "topup-1", `{"amount":"30000"}`)
	flow.expect(rec, http.StatusCreated, "retry after Redis lost the key")
	if rec.Header().Get("Idempotent-Replayed") != "" {
		t.Error("response came from Redis, but the key was deleted")
	}
	if got, want := decode[flowTopup](t, rec), decode[flowTopup](t, first); got != want {
		t.Errorf("topup = %+v, want the first topup %+v", got, want)
	}
	flow.expectBalance(budi, "30000.00")
	flow.expectLedgerRows(referenceFor(budi, endpointTopup, "topup-1"), 1)

	// 2. Redis lupa, isi beda: ledger menolak dengan jawaban yang sama seperti middleware.
	flow.forgetIdempotencyKey(budi, endpointTopup, "topup-1")
	rec = flow.sendTopup(budi, "topup-1", `{"amount":"40000"}`)
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "reused key caught by the ledger")
	flow.expectBalance(budi, "30000.00")
}

// sendTopup mengirim body apa adanya (bukan lewat json.Marshal), supaya test bisa mengatur spasi.
func (f authFlow) sendTopup(p transferParty, idempotencyKey, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/wallet/topup/simulated", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.access)
	req.Header.Set("Idempotency-Key", idempotencyKey)
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// expectLedgerType memastikan reference_id tercatat tepat satu baris dengan jenis tertentu.
func (f authFlow) expectLedgerType(referenceID, want string) {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), "SELECT type FROM transactions WHERE reference_id = $1", referenceID)
	if err != nil {
		f.t.Fatalf("query ledger types: %v", err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		f.t.Fatalf("read ledger types: %v", err)
	}
	if len(got) != 1 || got[0] != want {
		f.t.Errorf("ledger types for %s = %v, want [%s]", referenceID, got, want)
	}
}
