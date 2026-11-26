//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testredis"
)

// Test di file ini menjalankan transfer dari request HTTP sampai Redis (catatan idempotency) dan
// PostgreSQL (saldo dan ledger) asli. Yang dibuktikan: setiap Idempotency-Key memindahkan uang
// paling banyak sekali, baik lewat catatan Redis maupun lewat reference_id di ledger.

// flowTransfer dibaca lewat struct lokal, bukan transferResponse, supaya nama field yang berubah ketahuan.
type flowTransfer struct {
	ReferenceID  string `json:"reference_id"`
	FromWalletID string `json:"from_wallet_id"`
	ToWalletID   string `json:"to_wallet_id"`
	Amount       string `json:"amount"`
	BalanceAfter string `json:"balance_after"`
	Currency     string `json:"currency"`
	CreatedAt    string `json:"created_at"`
}

// transferParty adalah user yang sudah login beserta ID wallet-nya.
type transferParty struct {
	userID   string
	access   string
	walletID string
}

func TestTransferFlow(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	sari := flow.party("sari@example.com")
	flow.setBalance(budi, "100000.00")

	// 1. Transfer pertama: uang berpindah, struk berisi saldo pengirim saja.
	body := `{"to_wallet_id":"` + sari.walletID + `","amount":"25000.50"}`
	first := flow.sendTransfer(budi, "budi-1", body)
	flow.expect(first, http.StatusCreated, "first transfer")
	if first.Header().Get("Idempotent-Replayed") != "" {
		t.Error("first transfer is marked as replayed")
	}
	receipt := decode[flowTransfer](t, first)
	wantReference := referenceFor(budi, "wallet-transfer", "budi-1")
	if receipt.ReferenceID != wantReference || receipt.FromWalletID != budi.walletID ||
		receipt.ToWalletID != sari.walletID || receipt.Amount != "25000.50" ||
		receipt.BalanceAfter != "74999.50" || receipt.Currency != "IDR" {
		t.Errorf("receipt = %+v, want reference %s, Budi → Sari, 25000.50, balance_after 74999.50 IDR",
			receipt, wantReference)
	}
	if !strings.HasSuffix(receipt.CreatedAt, "Z") {
		t.Errorf("created_at = %q, want UTC (suffix Z)", receipt.CreatedAt)
	}
	flow.expectBalances(budi, "74999.50", sari, "25000.50")
	flow.expectLedgerRows(wantReference, 2)

	// 2. Retry dengan key sama; urutan field dan spasi berbeda tetap request yang sama.
	retryBody := `{ "amount": "25000.50", "to_wallet_id": "` + sari.walletID + `" }`
	retry := flow.sendTransfer(budi, "budi-1", retryBody)
	flow.expect(retry, http.StatusCreated, "retry")
	if retry.Header().Get("Idempotent-Replayed") != "true" {
		t.Error("retry is not marked as replayed")
	}
	if retry.Body.String() != first.Body.String() {
		t.Errorf("retry body = %s, want the first response %s", retry.Body.String(), first.Body.String())
	}
	flow.expectBalances(budi, "74999.50", sari, "25000.50")
	flow.expectLedgerRows(wantReference, 2)

	// 3. Key sama dengan isi berbeda ditolak tanpa memindahkan uang.
	rec := flow.sendTransfer(budi, "budi-1", `{"to_wallet_id":"`+sari.walletID+`","amount":"1.00"}`)
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "reused key")
	flow.expectBalances(budi, "74999.50", sari, "25000.50")

	// 4. Saldo kurang: 422 disimpan, retry dengan key sama menerima 422 yang sama.
	tooMuch := `{"to_wallet_id":"` + sari.walletID + `","amount":"999999.00"}`
	rec = flow.sendTransfer(budi, "budi-2", tooMuch)
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "INSUFFICIENT_BALANCE", "insufficient balance")
	rec = flow.sendTransfer(budi, "budi-2", tooMuch)
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "INSUFFICIENT_BALANCE", "insufficient balance retry")
	if rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Error("422 retry is not replayed")
	}
	flow.expectLedgerRows(referenceFor(budi, "wallet-transfer", "budi-2"), 0)

	// 5. Wallet tujuan tidak ada: 404 tidak disimpan, jadi key yang sama boleh dipakai
	// lagi setelah wallet tujuan diperbaiki.
	rec = flow.sendTransfer(budi, "budi-3", `{"to_wallet_id":"`+uuid.NewString()+`","amount":"1000.00"}`)
	flow.expectRejected(rec, http.StatusNotFound, "RECIPIENT_NOT_FOUND", "unknown recipient")
	rec = flow.sendTransfer(budi, "budi-3", `{"to_wallet_id":"`+sari.walletID+`","amount":"1000.00"}`)
	flow.expect(rec, http.StatusCreated, "fixed recipient with the same key")
	flow.expectBalances(budi, "73999.50", sari, "26000.50")

	// 6. Transfer ke wallet sendiri ditolak.
	rec = flow.sendTransfer(sari, "sari-1", `{"to_wallet_id":"`+sari.walletID+`","amount":"1.00"}`)
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "SELF_TRANSFER", "self transfer")
	flow.expectBalances(budi, "73999.50", sari, "26000.50")
}

// Dua tab atau client yang retry terlalu cepat bisa mengirim request kembar bersamaan. Hanya satu
// yang boleh diproses handler; sisanya menerima 409 (masih diproses) atau hasil yang diputar ulang.
func TestTransferFlow_ConcurrentSameKey(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	sari := flow.party("sari@example.com")
	flow.setBalance(budi, "100000.00")
	body := `{"to_wallet_id":"` + sari.walletID + `","amount":"10000.00"}`

	recs := sendTogether(10, func() *httptest.ResponseRecorder {
		return flow.sendTransfer(budi, "budi-twin", body)
	})
	expectProcessedOnce(t, recs)
	flow.expectBalances(budi, "90000.00", sari, "10000.00")
	flow.expectLedgerRows(referenceFor(budi, "wallet-transfer", "budi-twin"), 2)
}

// Catatan Redis bisa hilang (restart tanpa persistence, eviction). reference_id di ledger tetap
// mencegah uang berpindah dua kali untuk key yang sama.
func TestTransferFlow_LedgerBackstop(t *testing.T) {
	flow := newAuthFlow(t)
	budi := flow.party("budi@example.com")
	sari := flow.party("sari@example.com")
	flow.setBalance(budi, "100000.00")
	body := `{"to_wallet_id":"` + sari.walletID + `","amount":"30000.00"}`

	first := flow.sendTransfer(budi, "budi-1", body)
	flow.expect(first, http.StatusCreated, "first transfer")

	// 1. Redis lupa, isi sama: handler jalan lagi, repository mengembalikan transfer lama.
	flow.forgetIdempotencyKey(budi, "wallet-transfer", "budi-1")
	rec := flow.sendTransfer(budi, "budi-1", body)
	flow.expect(rec, http.StatusCreated, "retry after Redis lost the key")
	if rec.Header().Get("Idempotent-Replayed") != "" {
		t.Error("response came from Redis, but the key was deleted")
	}
	if got, want := decode[flowTransfer](t, rec), decode[flowTransfer](t, first); got != want {
		t.Errorf("transfer = %+v, want the first transfer %+v", got, want)
	}
	flow.expectBalances(budi, "70000.00", sari, "30000.00")
	flow.expectLedgerRows(referenceFor(budi, "wallet-transfer", "budi-1"), 2)

	// 2. Redis lupa, isi beda: ledger menolak dengan jawaban yang sama seperti middleware.
	flow.forgetIdempotencyKey(budi, "wallet-transfer", "budi-1")
	rec = flow.sendTransfer(budi, "budi-1", `{"to_wallet_id":"`+sari.walletID+`","amount":"1.00"}`)
	flow.expectRejected(rec, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "reused key caught by the ledger")
	flow.expectBalances(budi, "70000.00", sari, "30000.00")
}

// sendTogether menjalankan send n kali bersamaan: semua goroutine menunggu aba-aba yang sama,
// supaya request benar-benar berebut di middleware Idempotency.
func sendTogether(n int, send func() *httptest.ResponseRecorder) []*httptest.ResponseRecorder {
	recs := make([]*httptest.ResponseRecorder, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			recs[i] = send()
		})
	}
	close(start)
	wg.Wait()
	return recs
}

// expectProcessedOnce memeriksa hasil request kembar: tepat satu diproses handler (201 tanpa
// Idempotent-Replayed), sisanya 409 IDEMPOTENCY_IN_PROGRESS + Retry-After atau 201 yang diputar ulang.
func expectProcessedOnce(t *testing.T, recs []*httptest.ResponseRecorder) {
	t.Helper()
	var processed, inProgress, replayed int
	for i, rec := range recs {
		switch {
		case rec.Code == http.StatusCreated && rec.Header().Get("Idempotent-Replayed") == "":
			processed++
		case rec.Code == http.StatusCreated:
			replayed++
		case rec.Code == http.StatusConflict && errorCode(t, rec) == "IDEMPOTENCY_IN_PROGRESS":
			inProgress++
			if rec.Header().Get("Retry-After") == "" {
				t.Errorf("request %d: 409 without Retry-After", i)
			}
		default:
			t.Errorf("request %d: status %d, body %s", i, rec.Code, rec.Body.String())
		}
	}
	t.Logf("processed %d, in progress %d, replayed %d", processed, inProgress, replayed)
	if processed != 1 {
		t.Errorf("handler processed %d requests, want exactly 1", processed)
	}
}

// party mendaftarkan user, login, dan membaca ID wallet-nya.
func (f authFlow) party(email string) transferParty {
	f.t.Helper()
	user := f.register(email)
	session := f.login(email)
	return transferParty{userID: user.ID, access: session.access, walletID: f.wallet(session.access).ID}
}

// setBalance mengisi saldo langsung di database. Lebih cepat daripada top-up, dan bisa mengisi
// nominal bersen yang ditolak aturan top-up.
func (f authFlow) setBalance(p transferParty, balance string) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), "UPDATE wallets SET balance = $1 WHERE id = $2", balance, p.walletID); err != nil {
		f.t.Fatalf("set balance: %v", err)
	}
}

// sendTransfer mengirim body apa adanya (bukan lewat json.Marshal), supaya test bisa mengatur
// urutan field dan spasi.
func (f authFlow) sendTransfer(from transferParty, idempotencyKey, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/wallet/transfer", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+from.access)
	req.Header.Set("Idempotency-Key", idempotencyKey)
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// expectBalances membaca kedua saldo lewat GET /wallet milik masing-masing user.
func (f authFlow) expectBalances(a transferParty, wantA string, b transferParty, wantB string) {
	f.t.Helper()
	f.expectBalance(a, wantA)
	f.expectBalance(b, wantB)
}

// expectBalance membaca saldo satu user lewat GET /wallet miliknya.
func (f authFlow) expectBalance(p transferParty, want string) {
	f.t.Helper()
	if got := f.wallet(p.access).Balance; got != want {
		f.t.Errorf("balance of %s = %s, want %s", p.walletID, got, want)
	}
}

// expectLedgerRows menghitung baris ledger dengan reference_id tertentu.
func (f authFlow) expectLedgerRows(referenceID string, want int) {
	f.t.Helper()
	var got int
	err := f.pool.QueryRow(f.t.Context(), "SELECT count(*) FROM transactions WHERE reference_id = $1", referenceID).Scan(&got)
	if err != nil {
		f.t.Fatalf("count ledger rows: %v", err)
	}
	if got != want {
		f.t.Errorf("ledger rows for %s = %d, want %d", referenceID, got, want)
	}
}

// forgetIdempotencyKey menghapus catatan idempotency langsung di Redis, seperti Redis yang
// kehilangan data. Format key ditulis sebagai teks supaya perubahan format ketahuan.
func (f authFlow) forgetIdempotencyKey(p transferParty, endpoint, value string) {
	f.t.Helper()
	key := "idempotency:" + p.userID + ":" + endpoint + ":" + value
	deleted, err := testredis.Client(f.t).Del(f.t.Context(), key).Result()
	if err != nil {
		f.t.Fatalf("delete idempotency key: %v", err)
	}
	if deleted != 1 {
		f.t.Fatalf("deleted %d keys named %s, want 1", deleted, key)
	}
}

// referenceFor menghitung reference_id yang diharapkan untuk key milik user ini di endpoint
// tertentu. Nama endpoint ditulis sebagai teks oleh pemanggil, bukan konstanta router.
func referenceFor(p transferParty, endpoint, value string) string {
	return idempotency.Key{Subject: p.userID, Endpoint: endpoint, Value: value}.ReferenceID().String()
}
