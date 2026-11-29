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

// historyBase adalah jam acuan riwayat di test: 26 November 2026 10:00 WIB.
var historyBase = time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC)

func TestListWalletTransactions(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budiWalletID, merchantID := ledgerOwners(t, pool) // budi@example.com dan satu merchant
	sari := walletWithBalance(t, pool, "sari@example.com", 0)

	oldest := insertHistoryRow(t, pool, budiWalletID, "topup_simulated", "100000.00", "100000.00", historyBase.Add(-2*time.Hour))
	middle := insertHistoryRow(t, pool, budiWalletID, "transfer_out", "25000.50", "74999.50", historyBase.Add(-time.Hour))
	newest := insertHistoryRow(t, pool, budiWalletID, "transfer_in", "0.50", "75000.00", historyBase)
	// Baris milik wallet lain dan merchant tidak boleh ikut, walau waktunya paling baru.
	insertHistoryRow(t, pool, sari.ID, "transfer_in", "25000.50", "25000.50", historyBase.Add(time.Minute))
	exec(t, pool, `INSERT INTO transactions (merchant_id, type, amount, balance_after, reference_id, payment_request_id, created_at)
		VALUES ($1, 'payment_in', 10.00, 10.00, $2, $3, $4)`,
		merchantID, uuid.New(), createPaymentRequest(t, pool, merchantID), historyBase.Add(time.Minute))

	got, err := repo.ListWalletTransactions(t.Context(), budiWalletID, domain.TransactionFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListWalletTransactions: %v", err)
	}
	assertIDs(t, got, newest, middle, oldest)

	// Isi baris dibaca utuh: jenis, uang, pemilik, dan waktu UTC.
	row := got[1]
	if row.Type != domain.TransactionTransferOut || row.Amount != 2_500_050 || row.BalanceAfter != 7_499_950 ||
		row.WalletID == nil || *row.WalletID != budiWalletID || row.MerchantID != nil || row.ReferenceID == uuid.Nil {
		t.Errorf("row = %+v, want Budi's transfer_out of Rp25.000,50 leaving Rp74.999,50", row)
	}
	if !row.CreatedAt.Equal(historyBase.Add(-time.Hour)) {
		t.Errorf("created_at = %v, want %v", row.CreatedAt, historyBase.Add(-time.Hour))
	}
	assertUTC(t, row.CreatedAt)
}

func TestListWalletTransactions_Filters(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)

	at := func(h int) time.Time { return historyBase.Add(time.Duration(h) * time.Hour) }
	topup := insertHistoryRow(t, pool, budi.ID, "topup_simulated", "100.00", "100.00", at(0))
	out := insertHistoryRow(t, pool, budi.ID, "transfer_out", "30.00", "70.00", at(1))
	in := insertHistoryRow(t, pool, budi.ID, "transfer_in", "5.00", "75.00", at(2))
	// Bukan refund_in: baris payment_* dan refund_* wajib menunjuk invoice (sejak 000009).
	topupMidtrans := insertHistoryRow(t, pool, budi.ID, "topup", "5.00", "80.00", at(3))

	tm := func(h int) *time.Time { v := at(h); return &v }
	tests := []struct {
		name   string
		filter domain.TransactionFilter // Limit 0 diisi 10
		want   []uuid.UUID
	}{
		{name: "one type", filter: domain.TransactionFilter{Types: []domain.TransactionType{domain.TransactionTransferOut}}, want: []uuid.UUID{out}},
		{
			name:   "several types",
			filter: domain.TransactionFilter{Types: []domain.TransactionType{domain.TransactionTransferIn, domain.TransactionTransferOut}},
			want:   []uuid.UUID{in, out},
		},
		{name: "type never in a wallet", filter: domain.TransactionFilter{Types: []domain.TransactionType{domain.TransactionPaymentIn}}, want: nil},
		// From inklusif: baris tepat di jam from ikut.
		{name: "from is inclusive", filter: domain.TransactionFilter{From: tm(1)}, want: []uuid.UUID{topupMidtrans, in, out}},
		// To eksklusif: baris tepat di jam to tidak ikut, jadi dua rentang berurutan tidak tumpang tindih.
		{name: "to is exclusive", filter: domain.TransactionFilter{To: tm(2)}, want: []uuid.UUID{out, topup}},
		{name: "from and to", filter: domain.TransactionFilter{From: tm(1), To: tm(3)}, want: []uuid.UUID{in, out}},
		{
			name:   "type and time together",
			filter: domain.TransactionFilter{Types: []domain.TransactionType{domain.TransactionTopupSimulated, domain.TransactionTransferIn}, From: tm(1)},
			want:   []uuid.UUID{in},
		},
		{name: "limit", filter: domain.TransactionFilter{Limit: 2}, want: []uuid.UUID{topupMidtrans, in}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.filter
			if f.Limit == 0 {
				f.Limit = 10
			}
			got, err := repo.ListWalletTransactions(t.Context(), budi.ID, f)
			if err != nil {
				t.Fatalf("ListWalletTransactions: %v", err)
			}
			assertIDs(t, got, tt.want...)
		})
	}
}

// Halaman demi halaman lewat cursor: setiap baris muncul tepat sekali, termasuk baris dengan
// created_at kembar (mis. beberapa INSERT dalam satu transaction memakai now() yang sama).
// Tanpa id sebagai pemutus seri, baris kembar di batas halaman bisa terlewat atau muncul dua kali.
func TestListWalletTransactions_CursorPaging(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)

	// Tujuh baris: tiga di jam yang sama persis, dua di jam lain yang juga kembar.
	times := []time.Time{
		historyBase, historyBase, historyBase,
		historyBase.Add(-time.Minute),
		historyBase.Add(-2 * time.Minute), historyBase.Add(-2 * time.Minute),
		historyBase.Add(-3 * time.Minute),
	}
	for _, ts := range times {
		insertHistoryRow(t, pool, budi.ID, "topup_simulated", "1.00", "1.00", ts)
	}
	all, err := repo.ListWalletTransactions(t.Context(), budi.ID, domain.TransactionFilter{Limit: 100})
	if err != nil || len(all) != len(times) {
		t.Fatalf("full list = %d rows, %v; want %d rows", len(all), err, len(times))
	}
	// Urutan harus total: created_at menurun, lalu id menurun untuk waktu yang sama.
	for i := 1; i < len(all); i++ {
		prev, cur := all[i-1], all[i]
		if cur.CreatedAt.After(prev.CreatedAt) || cur.CreatedAt.Equal(prev.CreatedAt) && cur.ID.String() >= prev.ID.String() {
			t.Fatalf("rows %d and %d are out of order: %v %s then %v %s", i-1, i, prev.CreatedAt, prev.ID, cur.CreatedAt, cur.ID)
		}
	}

	// Halaman berukuran 2 memotong kelompok baris kembar di tengah.
	var paged []domain.Transaction
	var cursor *domain.TransactionCursor
	for page := 0; page < 10; page++ {
		rows, err := repo.ListWalletTransactions(t.Context(), budi.ID, domain.TransactionFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		paged = append(paged, rows...)
		if len(rows) < 2 {
			break
		}
		last := rows[len(rows)-1]
		cursor = &domain.TransactionCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	assertIDs(t, paged, ids(all)...)

	// Cursor dan filter waktu bekerja bersama: sesudah baris pertama, sampai menit -2 (inklusif).
	from := historyBase.Add(-2 * time.Minute)
	rows, err := repo.ListWalletTransactions(t.Context(), budi.ID, domain.TransactionFilter{
		Limit: 100, From: &from, Cursor: &domain.TransactionCursor{CreatedAt: all[0].CreatedAt, ID: all[0].ID},
	})
	if err != nil {
		t.Fatalf("cursor with time filter: %v", err)
	}
	assertIDs(t, rows, ids(all[1:6])...)
}

// Limit 0 di SQL berarti "tanpa baris" dan tidak menghasilkan error, jadi bug pemanggil akan terlihat
// seperti riwayat kosong. Repository menolaknya.
func TestListWalletTransactions_InvalidLimit(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	budi := walletWithBalance(t, pool, "budi@example.com", 0)

	for _, limit := range []int{0, -1} {
		if _, err := repo.ListWalletTransactions(t.Context(), budi.ID, domain.TransactionFilter{Limit: limit}); err == nil {
			t.Errorf("limit %d: err = nil, want an error", limit)
		}
	}
}

func TestListWalletTransactions_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWalletRepository(pool)
	pool.Close()

	if _, err := repo.ListWalletTransactions(t.Context(), uuid.New(), domain.TransactionFilter{Limit: 1}); err == nil {
		t.Error("err = nil, want a database error")
	}
}

// insertHistoryRow menulis satu baris ledger wallet dengan created_at tertentu, lalu mengembalikan ID-nya.
// Ditulis lewat SQL langsung karena kode aplikasi selalu memakai now().
func insertHistoryRow(t *testing.T, pool *pgxpool.Pool, walletID uuid.UUID, typ, amount, balanceAfter string, createdAt time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO transactions (wallet_id, type, amount, balance_after, reference_id, created_at)
		VALUES ($1, $2, $3::numeric, $4::numeric, $5, $6)
		RETURNING id`,
		walletID, typ, amount, balanceAfter, uuid.New(), createdAt).Scan(&id)
	if err != nil {
		t.Fatalf("insert %s row: %v", typ, err)
	}
	return id
}

func ids(rows []domain.Transaction) []uuid.UUID {
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

func assertIDs(t *testing.T, got []domain.Transaction, want ...uuid.UUID) {
	t.Helper()
	if gotIDs := ids(got); !slices.Equal(gotIDs, want) {
		t.Errorf("rows = %v, want %v", gotIDs, want)
	}
}
