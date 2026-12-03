//go:build integration

package postgres_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// adminLedgerFixture berisi ledger dua wallet dan satu merchant. Baris payment memakai invoice
// sungguhan, karena payment_* dan refund_* wajib menunjuk invoice (sejak 000009).
type adminLedgerFixture struct {
	budiWallet, sariWallet, toko uuid.UUID
	invoice                      uuid.UUID
	// Urutan lengkap yang diharapkan: created_at lalu id, menurun.
	paymentIn, paymentOut uuid.UUID // menit 0, kembar
	transferIn            uuid.UUID // menit -1 (milik Sari)
	transferOut           uuid.UUID // menit -1 (milik Budi), kembar dengan transferIn
	topup                 uuid.UUID // menit -2
}

// all mengembalikan urutan lengkap; baris kembar diurutkan menurut id menurun.
func (f adminLedgerFixture) all() []uuid.UUID {
	desc := func(a, b uuid.UUID) []uuid.UUID {
		if uuidCompare(a, b) > 0 {
			return []uuid.UUID{a, b}
		}
		return []uuid.UUID{b, a}
	}
	return slices.Concat(desc(f.paymentIn, f.paymentOut), desc(f.transferIn, f.transferOut), []uuid.UUID{f.topup})
}

func newAdminLedgerFixture(t *testing.T, pool *pgxpool.Pool) adminLedgerFixture {
	t.Helper()
	var f adminLedgerFixture
	f.budiWallet, f.toko = ledgerOwners(t, pool) // budi@example.com dan toko@example.com
	f.sariWallet = walletWithBalance(t, pool, "sari@example.com", 0).ID
	f.invoice = createPaymentRequest(t, pool, f.toko)

	at := func(m int) time.Time { return listBase.Add(time.Duration(m) * time.Minute) }
	f.topup = insertHistoryRow(t, pool, f.budiWallet, "topup_simulated", "100.00", "100.00", at(-2))
	f.transferOut = insertHistoryRow(t, pool, f.budiWallet, "transfer_out", "30.00", "70.00", at(-1))
	f.transferIn = insertHistoryRow(t, pool, f.sariWallet, "transfer_in", "30.00", "30.00", at(-1))
	f.paymentOut = insertInvoiceRow(t, pool, "wallet_id", f.budiWallet, "payment_out", f.invoice, at(0))
	f.paymentIn = insertInvoiceRow(t, pool, "merchant_id", f.toko, "payment_in", f.invoice, at(0))
	return f
}

func TestListAdminTransactions(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	f := newAdminLedgerFixture(t, pool)

	all, err := repo.ListAdminTransactions(t.Context(), adminFilter(domain.AdminTransactionFilter{}))
	if err != nil {
		t.Fatalf("ListAdminTransactions: %v", err)
	}
	if got := adminIDs(all); !slices.Equal(got, f.all()) {
		t.Fatalf("order = %v, want %v (created_at, then id, descending)", got, f.all())
	}

	// Email pemilik ditemukan lewat wallet atau merchant, tergantung kolom mana yang terisi.
	byID := make(map[uuid.UUID]domain.AdminTransaction)
	for _, row := range all {
		byID[row.ID] = row
	}
	wantOwner := map[uuid.UUID]string{
		f.paymentIn: "toko@example.com", f.paymentOut: "budi@example.com", f.transferIn: "sari@example.com",
		f.transferOut: "budi@example.com", f.topup: "budi@example.com",
	}
	for id, email := range wantOwner {
		if got := byID[id].OwnerEmail; got != email {
			t.Errorf("owner of %s = %q, want %q", id, got, email)
		}
	}

	in, out := byID[f.paymentIn], byID[f.paymentOut]
	if in.MerchantID == nil || *in.MerchantID != f.toko || in.WalletID != nil || in.Type != domain.TransactionPaymentIn ||
		in.Amount != 1000 || in.PaymentRequestID == nil || *in.PaymentRequestID != f.invoice {
		t.Errorf("payment_in = %+v, want TokoKopi's Rp10 for invoice %s", in, f.invoice)
	}
	if out.WalletID == nil || *out.WalletID != f.budiWallet || out.PaymentRequestID == nil || *out.PaymentRequestID != f.invoice {
		t.Errorf("payment_out = %+v, want Budi's wallet and invoice %s", out, f.invoice)
	}
	// Top-up dan transfer tidak terkait invoice.
	if top := byID[f.topup]; top.PaymentRequestID != nil || top.BalanceAfter != 10000 {
		t.Errorf("topup = %+v, want no invoice and Rp100 after", top)
	}
	assertUTC(t, in.CreatedAt)

	// Satu baris per halaman, jadi setiap pasangan baris kembar terpotong di batas halaman. (Dengan
	// limit 2 batasnya jatuh tepat di antara pasangan, dan cursor tanpa id sebagai pemutus seri lolos.)
	var paged []uuid.UUID
	var cursor *domain.Cursor
	for page := 0; page < 10; page++ {
		rows, err := repo.ListAdminTransactions(t.Context(), domain.AdminTransactionFilter{
			TransactionFilter: domain.TransactionFilter{Limit: 1, Cursor: cursor},
		})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		paged = append(paged, adminIDs(rows)...)
		if len(rows) < 1 {
			break
		}
		last := rows[len(rows)-1]
		cursor = &domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if !slices.Equal(paged, f.all()) {
		t.Errorf("paged = %v, want %v", paged, f.all())
	}
}

func TestListAdminTransactions_Filters(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	f := newAdminLedgerFixture(t, pool)
	tm := func(m int) *time.Time { v := listBase.Add(time.Duration(m) * time.Minute); return &v }
	types := func(ts ...domain.TransactionType) domain.TransactionFilter {
		return domain.TransactionFilter{Types: ts}
	}
	unknown := uuid.New()

	tests := []struct {
		name   string
		filter domain.AdminTransactionFilter
		want   []uuid.UUID
	}{
		{"one wallet", domain.AdminTransactionFilter{WalletID: &f.budiWallet}, []uuid.UUID{f.paymentOut, f.transferOut, f.topup}},
		{"one merchant", domain.AdminTransactionFilter{MerchantID: &f.toko}, []uuid.UUID{f.paymentIn}},
		// ID merchant di kolom wallet_id tidak cocok dengan apa pun: kedua filter tidak tertukar.
		{"merchant id as wallet", domain.AdminTransactionFilter{WalletID: &f.toko}, nil},
		{"unknown owner", domain.AdminTransactionFilter{WalletID: &unknown}, nil},
		{"types across owners", domain.AdminTransactionFilter{TransactionFilter: types(domain.TransactionTransferIn, domain.TransactionPaymentIn)},
			[]uuid.UUID{f.paymentIn, f.transferIn}},
		{"wallet and type", domain.AdminTransactionFilter{WalletID: &f.budiWallet, TransactionFilter: types(domain.TransactionTransferIn)}, nil},
		// From inklusif, To eksklusif, sama dengan riwayat wallet.
		{"from is inclusive", domain.AdminTransactionFilter{TransactionFilter: domain.TransactionFilter{From: tm(0)}},
			f.all()[:2]},
		{"to is exclusive", domain.AdminTransactionFilter{TransactionFilter: domain.TransactionFilter{To: tm(-1)}}, []uuid.UUID{f.topup}},
		{"wallet and range", domain.AdminTransactionFilter{WalletID: &f.budiWallet, TransactionFilter: domain.TransactionFilter{From: tm(-1), To: tm(0)}},
			[]uuid.UUID{f.transferOut}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows, err := repo.ListAdminTransactions(t.Context(), adminFilter(tt.filter))
			if err != nil {
				t.Fatalf("ListAdminTransactions: %v", err)
			}
			if got := adminIDs(rows); !slices.Equal(got, tt.want) {
				t.Errorf("rows = %v, want %v", got, tt.want)
			}
		})
	}
}

// Index ini yang membuat daftar tanpa filter pemilik tidak mengurutkan seluruh ledger di setiap
// halaman (dicek dengan EXPLAIN saat T2.17d). Hasil query tetap benar tanpa index, jadi definisinya
// dicek langsung.
func TestTransactions_CreatedAtIndex(t *testing.T) {
	pool := testdb.New(t)
	want := "CREATE INDEX idx_transactions_created_at ON public.transactions USING btree (created_at DESC, id DESC)"
	got := queryString(t, pool, "SELECT indexdef FROM pg_indexes WHERE indexname = 'idx_transactions_created_at'")
	if got != want {
		t.Errorf("indexdef = %q\nwant %q", got, want)
	}
}

// Limit 0 di SQL berarti "tanpa baris" dan tidak menghasilkan error, jadi bug pemanggil akan terlihat
// seperti daftar kosong. Repository menolaknya.
func TestListAdminTransactions_InvalidLimit(t *testing.T) {
	repo := postgres.NewWalletRepository(testdb.New(t))

	for _, limit := range []int{0, -1} {
		filter := domain.AdminTransactionFilter{TransactionFilter: domain.TransactionFilter{Limit: limit}}
		if _, err := repo.ListAdminTransactions(t.Context(), filter); err == nil {
			t.Errorf("limit %d: err = nil, want an error", limit)
		}
	}
}

func TestListAdminTransactions_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	pool.Close()

	if _, err := repo.ListAdminTransactions(t.Context(), adminFilter(domain.AdminTransactionFilter{})); err == nil {
		t.Error("err = nil, want a database error")
	}
}

// insertInvoiceRow menulis satu baris payment_*/refund_* milik wallet atau merchant (ownerColumn)
// untuk invoice tertentu, dengan created_at tertentu.
func insertInvoiceRow(t *testing.T, pool *pgxpool.Pool, ownerColumn string, ownerID uuid.UUID, typ string, invoiceID uuid.UUID, createdAt time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO transactions (`+ownerColumn+`, type, amount, balance_after, reference_id, payment_request_id, created_at)
		VALUES ($1, $2, 10.00, 10.00, $3, $4, $5)
		RETURNING id`,
		ownerID, typ, uuid.New(), invoiceID, createdAt).Scan(&id)
	if err != nil {
		t.Fatalf("insert %s row: %v", typ, err)
	}
	return id
}

// adminFilter mengisi limit 100 bila kosong, supaya kasus test cukup menulis filternya.
func adminFilter(f domain.AdminTransactionFilter) domain.AdminTransactionFilter {
	if f.Limit == 0 {
		f.Limit = 100
	}
	return f
}

func adminIDs(rows []domain.AdminTransaction) []uuid.UUID {
	var out []uuid.UUID
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}
