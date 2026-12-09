//go:build integration

package httphandler

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testredis"
)

// Test beban (T4.3): puluhan sampai ratusan request uang dikirim bersamaan lewat router lengkap
// (Auth, rate limit Redis asli, Idempotency, handler, usecase, repository) ke PostgreSQL dan Redis
// asli. Data disiapkan lewat router allowAll, beban dikirim lewat router dengan limiter asli.
//
// Yang dibuktikan setelah setiap gelombang:
//   - setiap jawaban adalah hasil yang sah (tidak ada 5xx, deadlock, atau kode tak terduga);
//   - uang tidak tercipta atau hilang: total saldo semua wallet + merchant = total top-up;
//   - saldo setiap pemilik dijelaskan penuh oleh ledger-nya (kredit − debit);
//   - saldo sama dengan yang dijanjikan jawaban HTTP (struk 201 benar-benar terjadi, 422 tidak).
//
// Rencana memakai seed tetap: isi request sama setiap run, yang berubah hanya urutan goroutine
// mendapat gembok. Latensi dicatat lewat t.Logf; angkanya di bawah -race dan httptest (tanpa
// jaringan), jadi hanya gambaran, bukan benchmark throughput. Hasil run: docs/load-test.md.

// loadSeed sama setiap run supaya kegagalan bisa diulang.
const loadSeed = 43

// loadTopup adalah satu-satunya jalan uang masuk di test ini (top-up simulasi maksimal).
const loadTopup = "10000000.00"

// shot adalah satu request beban beserta waktu tempuhnya.
type shot struct {
	rec  *httptest.ResponseRecorder
	took time.Duration
}

// fire menjalankan send(0..n-1) bersamaan: semua goroutine menunggu aba-aba yang sama, seperti
// sendTogether, ditambah waktu tempuh per request dan waktu total gelombang.
func fire(n int, send func(i int) *httptest.ResponseRecorder) ([]shot, time.Duration) {
	shots := make([]shot, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			began := time.Now()
			rec := send(i)
			shots[i] = shot{rec: rec, took: time.Since(began)}
		})
	}
	began := time.Now()
	close(start)
	wg.Wait()
	return shots, time.Since(began)
}

// outcome meringkas jawaban menjadi teks, mis. "201", "201 replayed", "422 INSUFFICIENT_BALANCE".
func outcome(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	switch {
	case rec.Code < 300 && rec.Header().Get("Idempotent-Replayed") == "true":
		return fmt.Sprintf("%d replayed", rec.Code)
	case rec.Code < 300:
		return fmt.Sprint(rec.Code)
	}
	return fmt.Sprintf("%d %s", rec.Code, errorCode(t, rec))
}

// report mencatat jumlah tiap hasil dan latensi gelombang, lalu menolak hasil di luar allowed.
func report(t *testing.T, wave string, shots []shot, elapsed time.Duration, allowed ...string) map[string]int {
	t.Helper()
	counts := map[string]int{}
	took := make([]time.Duration, 0, len(shots))
	for i, s := range shots {
		got := outcome(t, s.rec)
		counts[got]++
		took = append(took, s.took)
		if !slices.Contains(allowed, got) {
			t.Errorf("%s: request %d = %s, want one of %v; body: %s", wave, i, got, allowed, s.rec.Body.String())
		}
	}
	slices.Sort(took)
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		parts = append(parts, fmt.Sprintf("%s ×%d", k, counts[k]))
	}
	t.Logf("%s: %d requests in %v; %s; latency p50 %v, p95 %v, max %v", wave, len(shots),
		elapsed.Round(time.Millisecond), strings.Join(parts, ", "),
		percentile(took, 50), percentile(took, 95), took[len(took)-1].Round(time.Millisecond))
	return counts
}

// percentile memakai metode nearest-rank pada data yang sudah urut.
func percentile(sorted []time.Duration, p int) time.Duration {
	rank := (p*len(sorted) + 99) / 100
	return sorted[max(rank, 1)-1].Round(time.Millisecond)
}

// sen mengubah teks uang API ("1234.56") menjadi sen lewat ParseMoney milik domain.
func sen(t *testing.T, amount string) int64 {
	t.Helper()
	m, err := domain.ParseMoney(amount)
	if err != nil {
		t.Fatalf("parse money %q: %v", amount, err)
	}
	return int64(m)
}

// randomAmount memilih nominal bersen antara minRupiah dan maxRupiah, sebagai teks API.
func randomAmount(rng *rand.Rand, minRupiah, maxRupiah int64) string {
	cents := minRupiah*100 + rng.Int64N((maxRupiah-minRupiah)*100+1)
	return domain.Money(cents).String()
}

// loadParties mendaftarkan n user lewat router allowAll dan mengisi saldo masing-masing lewat
// top-up simulasi, supaya seluruh uang di test tercatat di ledger sejak awal. Register dan login
// (Argon2id, lambat di bawah -race) dijalankan bersamaan; jawaban diperiksa setelah semua selesai,
// karena t.Fatalf hanya boleh dipanggil dari goroutine test.
func (f authFlow) loadParties(prefix string, n int) []transferParty {
	f.t.Helper()
	email := func(i int) string { return fmt.Sprintf("%s-%02d@example.com", prefix, i) }
	credentials := func(i int) map[string]string { return map[string]string{"email": email(i), "password": flowPassword} }
	registered, _ := fire(n, func(i int) *httptest.ResponseRecorder {
		return f.send(call{method: http.MethodPost, path: "/api/v1/auth/register", body: credentials(i)})
	})
	loggedIn, _ := fire(n, func(i int) *httptest.ResponseRecorder {
		return f.send(call{method: http.MethodPost, path: "/api/v1/auth/login", body: credentials(i)})
	})
	parties := make([]transferParty, n)
	for i := range parties {
		f.expect(registered[i].rec, http.StatusCreated, "register "+email(i))
		f.expect(loggedIn[i].rec, http.StatusOK, "login "+email(i))
		session := sessionFrom(f.t, loggedIn[i].rec)
		parties[i] = transferParty{userID: session.user.ID, access: session.access, walletID: f.wallet(session.access).ID}
		f.expect(f.sendTopup(parties[i], "seed", `{"amount":"`+loadTopup+`"}`), http.StatusCreated, "seed top-up")
	}
	return parties
}

// loadRouter adalah router yang sama dengan limiter Redis asli (seperti main.go).
func (f authFlow) loadRouter() authFlow {
	f.t.Helper()
	return f.withRateLimiter(ratelimit.NewLimiter(testredis.Client(f.t)))
}

// plannedTransfer adalah satu transfer di rencana beban.
type plannedTransfer struct {
	from, to int
	key      string
	body     string
	amount   string
}

// planTransfers membuat rencana: setiap user mengirim ke tetangga kiri dan kanannya, jadi setiap
// pasangan wallet bertetangga saling mengirim (A → B dan B → A bersamaan). Tanpa urutan gembok UUID,
// pola ini yang membuat deadlock. Nominal acak membuat sebagian transfer gagal karena saldo kurang.
func planTransfers(rng *rand.Rand, parties []transferParty, rounds int, maxRupiah int64) []plannedTransfer {
	n := len(parties)
	var plan []plannedTransfer
	for round := range rounds {
		for i := range parties {
			to := (i + 1) % n
			if round%2 == 1 {
				to = (i + n - 1) % n
			}
			amount := randomAmount(rng, 1, maxRupiah)
			plan = append(plan, plannedTransfer{
				from: i, to: to, amount: amount,
				key:  fmt.Sprintf("load-%d-%d", round, i),
				body: `{"to_wallet_id":"` + parties[to].walletID + `","amount":"` + amount + `"}`,
			})
		}
	}
	return plan
}

// overdraw mengganti nominal setiap transfer ke-every di rencana dengan nominal di atas saldo
// terbesar yang mungkin dimiliki pengirim, jadi transfer itu pasti ditolak 422 apa pun urutannya.
func overdraw(plan []plannedTransfer, parties []transferParty, every int, amount string) {
	for i := 0; i < len(plan); i += every {
		plan[i].amount = amount
		plan[i].body = `{"to_wallet_id":"` + parties[plan[i].to].walletID + `","amount":"` + amount + `"}`
	}
}

// sendPlanned mengirim satu transfer dari rencana.
func (f authFlow) sendPlanned(parties []transferParty, p plannedTransfer) *httptest.ResponseRecorder {
	return f.sendTransfer(parties[p.from], p.key, p.body)
}

// applyTransfers menghitung saldo yang dijanjikan jawaban HTTP: hanya 201 yang memindahkan uang.
func applyTransfers(t *testing.T, plan []plannedTransfer, shots []shot, balances []int64) {
	t.Helper()
	for i, p := range plan {
		if shots[i].rec.Code == http.StatusCreated {
			balances[p.from] -= sen(t, p.amount)
			balances[p.to] += sen(t, p.amount)
		}
	}
}

// expectWalletBalances membandingkan saldo setiap wallet dengan saldo yang dijanjikan jawaban HTTP.
func (f authFlow) expectWalletBalances(parties []transferParty, want []int64) {
	f.t.Helper()
	for i, p := range parties {
		f.expectBalance(p, domain.Money(want[i]).String())
	}
}

// reconcileLedger memeriksa seluruh database: saldo setiap wallet dan merchant sama dengan jumlah
// kredit dikurangi debit di ledger-nya, dan total saldo sama dengan total top-up (satu-satunya
// jalan uang masuk). Arah baris diambil dari domain (IsCredit), bukan ditulis ulang di SQL.
func (f authFlow) reconcileLedger(wantTotal int64) {
	f.t.Helper()
	ctx := f.t.Context()
	rows, err := f.pool.Query(ctx, `
		SELECT coalesce(wallet_id, merchant_id)::text, type, (amount * 100)::bigint FROM transactions`)
	if err != nil {
		f.t.Fatalf("read ledger: %v", err)
	}
	defer rows.Close()
	fromLedger := map[string]int64{}
	var toppedUp int64
	for rows.Next() {
		var owner, kind string
		var amount int64
		if err := rows.Scan(&owner, &kind, &amount); err != nil {
			f.t.Fatalf("scan ledger: %v", err)
		}
		if domain.TransactionType(kind).IsCredit() {
			fromLedger[owner] += amount
		} else {
			fromLedger[owner] -= amount
		}
		if kind == string(domain.TransactionTopupSimulated) {
			toppedUp += amount
		}
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("read ledger: %v", err)
	}

	balances, err := f.pool.Query(ctx, `
		SELECT id::text, (balance * 100)::bigint FROM wallets
		UNION ALL
		SELECT id::text, (balance * 100)::bigint FROM merchants`)
	if err != nil {
		f.t.Fatalf("read balances: %v", err)
	}
	defer balances.Close()
	var total int64
	for balances.Next() {
		var owner string
		var balance int64
		if err := balances.Scan(&owner, &balance); err != nil {
			f.t.Fatalf("scan balance: %v", err)
		}
		total += balance
		if balance != fromLedger[owner] {
			f.t.Errorf("owner %s: balance %s, ledger explains %s", owner,
				domain.Money(balance), domain.Money(fromLedger[owner]))
		}
	}
	if err := balances.Err(); err != nil {
		f.t.Fatalf("read balances: %v", err)
	}
	if total != wantTotal || toppedUp != wantTotal {
		f.t.Errorf("total balance %s, total top-up %s, want both %s",
			domain.Money(total), domain.Money(toppedUp), domain.Money(wantTotal))
	}
}

// countLedger menghitung baris ledger satu jenis.
func (f authFlow) countLedger(kind string) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.t.Context(), "SELECT count(*) FROM transactions WHERE type = $1", kind).Scan(&n); err != nil {
		f.t.Fatalf("count %s rows: %v", kind, err)
	}
	return n
}

// 50 user, 100 transfer bersamaan (setiap pasangan tetangga saling mengirim), lalu 100 request
// yang sama diulang bersamaan dengan Idempotency-Key yang sama.
func TestLoad_ConcurrentTransfers(t *testing.T) {
	setup := newAuthFlow(t)
	parties := setup.loadParties("transfer", 50)
	load := setup.loadRouter()
	rng := rand.New(rand.NewPCG(loadSeed, 1))
	// Dua putaran, maks. Rp6 juta per transfer dari saldo Rp10 juta.
	plan := planTransfers(rng, parties, 2, 6_000_000)
	// Saldo tertinggi yang mungkin: Rp10 juta + dua kiriman masuk maks. Rp6 juta = Rp22 juta.
	overdraw(plan, parties, 5, "30000000.00")

	// 1. Gelombang pertama: setiap jawaban 201 atau 422 saldo kurang.
	first, elapsed := fire(len(plan), func(i int) *httptest.ResponseRecorder {
		return load.sendPlanned(parties, plan[i])
	})
	counts := report(t, "1. 100 concurrent transfers", first, elapsed, "201", "422 INSUFFICIENT_BALANCE")
	if counts["422 INSUFFICIENT_BALANCE"] < len(plan)/5 {
		t.Errorf("1. %d insufficient balance, want at least the %d overdrawn transfers",
			counts["422 INSUFFICIENT_BALANCE"], len(plan)/5)
	}
	if out, in := load.countLedger("transfer_out"), load.countLedger("transfer_in"); out != counts["201"] || in != counts["201"] {
		t.Errorf("1. ledger has %d transfer_out and %d transfer_in rows, want %d each", out, in, counts["201"])
	}
	want := make([]int64, len(parties))
	for i := range want {
		want[i] = sen(t, loadTopup)
	}
	applyTransfers(t, plan, first, want)
	load.expectWalletBalances(parties, want)
	load.reconcileLedger(int64(len(parties)) * sen(t, loadTopup))

	// 2. Semua request diulang bersamaan dengan key yang sama: tidak ada yang diproses ulang, setiap
	//    jawaban sama persis dengan jawaban pertama (termasuk 422 yang tersimpan).
	second, elapsed := fire(len(plan), func(i int) *httptest.ResponseRecorder {
		return load.sendPlanned(parties, plan[i])
	})
	report(t, "2. the same 100 transfers again", second, elapsed, "201 replayed", "422 INSUFFICIENT_BALANCE")
	for i := range plan {
		if second[i].rec.Code != first[i].rec.Code || second[i].rec.Body.String() != first[i].rec.Body.String() ||
			second[i].rec.Header().Get("Idempotent-Replayed") != "true" {
			t.Errorf("2. request %d: %d %s (replayed %q), want the stored %d %s", i,
				second[i].rec.Code, second[i].rec.Body.String(), second[i].rec.Header().Get("Idempotent-Replayed"),
				first[i].rec.Code, first[i].rec.Body.String())
		}
	}
	load.expectWalletBalances(parties, want)
	load.reconcileLedger(int64(len(parties)) * sen(t, loadTopup))
}

// 4 merchant × 25 invoice dibayar 10 user. Lalu bersamaan: 100 refund (lewat dashboard), 8 refund
// kedua untuk invoice yang sama dengan key lain (lewat API key), dan 50 transfer antar pembayar.
// Refund mengunci invoice → wallet → merchant, transfer mengunci dua wallet berurutan UUID; keduanya
// berebut wallet pembayar yang sama.
func TestLoad_ConcurrentRefundsAndTransfers(t *testing.T) {
	setup := newAuthFlow(t)
	payers := setup.loadParties("payer", 10)
	rng := rand.New(rand.NewPCG(loadSeed, 2))

	type invoice struct {
		id       string
		merchant flowMerchant
		payer    int
		amount   string
	}
	var invoices []invoice
	for m := range 4 {
		merchant := setup.merchant(fmt.Sprintf("toko-%d@example.com", m))
		for range 25 {
			payer := len(invoices) % len(payers)
			amount := randomAmount(rng, 10_000, 150_000)
			id := setup.paidInvoice(merchant, payers[payer], amount)
			invoices = append(invoices, invoice{id: id, merchant: merchant, payer: payer, amount: amount})
		}
	}
	// Saldo pembayar setelah membayar, sebelum beban.
	want := make([]int64, len(payers))
	for i := range want {
		want[i] = sen(t, loadTopup)
	}
	for _, inv := range invoices {
		want[inv.payer] -= sen(t, inv.amount)
	}
	// Saldo pembayar Rp8,5–9,5 juta; maks. Rp3 juta per transfer, lima transfer per pembayar.
	transfers := planTransfers(rng, payers, 5, 3_000_000)

	load := setup.loadRouter()
	const reason = `{"reason":"load test"}`
	refunds := len(invoices)
	// Dua refund kedua per merchant: invoice ke-0 dan ke-12 milik merchant itu.
	var duplicates []invoice
	for i, inv := range invoices {
		if i%25 == 0 || i%25 == 12 {
			duplicates = append(duplicates, inv)
		}
	}
	shots, elapsed := fire(refunds+len(duplicates)+len(transfers), func(i int) *httptest.ResponseRecorder {
		switch {
		case i < refunds:
			inv := invoices[i]
			return load.sendRefund(dashboardRefundPath(inv.id), inv.merchant.access, "refund-"+inv.id, reason)
		case i < refunds+len(duplicates):
			inv := duplicates[i-refunds]
			return load.sendRefund(refundAPIPath(inv.id), inv.merchant.apiKey, "again-"+inv.id, reason)
		default:
			return load.sendPlanned(payers, transfers[i-refunds-len(duplicates)])
		}
	})
	report(t, "refunds", shots[:refunds+len(duplicates)], elapsed, "201", "409 PAYMENT_ALREADY_REFUNDED")
	transferShots := shots[refunds+len(duplicates):]
	report(t, "transfers", transferShots, elapsed, "201", "422 INSUFFICIENT_BALANCE")

	// Setiap invoice: tepat satu refund succeeded (dari pintu mana pun), sisanya 409.
	succeeded := map[string]int{}
	for i, s := range shots[:refunds+len(duplicates)] {
		if s.rec.Code != http.StatusCreated {
			continue
		}
		got := decode[flowRefund](t, s.rec)
		if got.Status != "succeeded" {
			t.Errorf("refund request %d: status %s, want succeeded", i, got.Status)
		}
		succeeded[got.PaymentID]++
	}
	for _, inv := range invoices {
		if succeeded[inv.id] != 1 {
			t.Errorf("invoice %s: %d succeeded refunds, want 1", inv.id, succeeded[inv.id])
		}
		want[inv.payer] += sen(t, inv.amount)
	}
	var refunded, events int
	err := setup.pool.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM payment_requests WHERE status = 'refunded'),
		       (SELECT count(*) FROM webhook_logs WHERE event_type = 'refund.succeeded')`).Scan(&refunded, &events)
	if err != nil {
		t.Fatalf("count refunds: %v", err)
	}
	if refunded != len(invoices) || events != len(invoices) {
		t.Errorf("refunded invoices %d, refund.succeeded events %d, want %d each", refunded, events, len(invoices))
	}
	if n := load.countLedger("refund_in"); n != len(invoices) {
		t.Errorf("refund_in rows = %d, want %d", n, len(invoices))
	}

	// Merchant menerima tepat jumlah invoice-nya dan mengembalikan semuanya.
	for m := range 4 {
		load.expectMerchantBalance(invoices[m*25].merchant, "0.00")
	}
	applyTransfers(t, transfers, transferShots, want)
	load.expectWalletBalances(payers, want)
	load.reconcileLedger(int64(len(payers)) * sen(t, loadTopup))
}

// Satu user mengirim 30 transfer bersamaan dengan key berbeda, padahal jatah transfer-user 20 per
// menit. Yang ditolak 429 tidak memindahkan uang dan tidak meninggalkan catatan idempotency.
func TestLoad_RateLimitedBurst(t *testing.T) {
	setup := newAuthFlow(t)
	parties := setup.loadParties("burst", 2)
	budi, sari := parties[0], parties[1]
	load := setup.loadRouter()
	body := `{"to_wallet_id":"` + sari.walletID + `","amount":"1000.00"}`

	shots, elapsed := fire(30, func(i int) *httptest.ResponseRecorder {
		return load.sendTransfer(budi, fmt.Sprintf("burst-%d", i), body)
	})
	counts := report(t, "30 transfers from one user", shots, elapsed, "201", "429 RATE_LIMITED")

	// Jatah GCRA: 20 sekaligus, lalu satu lagi setiap 3 detik (60 detik / 20).
	allowed := counts["201"]
	if most := 20 + int(elapsed/(3*time.Second)); allowed < 20 || allowed > most {
		t.Errorf("allowed %d transfers in %v, want 20..%d", allowed, elapsed, most)
	}
	for i, s := range shots {
		if s.rec.Code != http.StatusTooManyRequests {
			continue
		}
		if s.rec.Header().Get("Retry-After") == "" {
			t.Errorf("request %d: 429 without Retry-After", i)
		}
		key := "idempotency:" + budi.userID + ":wallet-transfer:" + fmt.Sprintf("burst-%d", i)
		if n, err := testredis.Client(t).Exists(t.Context(), key).Result(); err != nil || n != 0 {
			t.Errorf("request %d: idempotency record exists = %d (err %v), want none after 429", i, n, err)
		}
	}
	if n := load.countLedger("transfer_out"); n != allowed {
		t.Errorf("transfer_out rows = %d, want %d", n, allowed)
	}
	moved := int64(allowed) * sen(t, "1000.00")
	load.expectBalances(budi, domain.Money(sen(t, loadTopup)-moved).String(),
		sari, domain.Money(sen(t, loadTopup)+moved).String())
	load.reconcileLedger(2 * sen(t, loadTopup))
}
