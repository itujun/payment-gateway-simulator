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

func TestListMerchantRefunds(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefundRepository(pool)
	toko := merchantFor(t, pool, "toko")
	lain := merchantFor(t, pool, "lain")

	invoice := insertInvoiceAt(t, pool, toko, "10.00", listBase)
	exec(t, pool, "UPDATE payment_requests SET description = 'Kopi susu' WHERE id = $1", invoice)
	plain := insertInvoiceAt(t, pool, toko, "20.00", listBase)

	// Refund failed untuk invoice yang sama boleh berulang; yang terbaru berhasil.
	newest := insertRefundAt(t, pool, toko, invoice, "succeeded", listBase)
	// Tiga refund punya created_at kembar, supaya urutan id ikut diuji.
	var twins []uuid.UUID
	for range 3 {
		twins = append(twins, insertRefundAt(t, pool, toko, invoice, "failed", listBase.Add(-time.Minute)))
	}
	oldest := insertRefundAt(t, pool, toko, plain, "failed", listBase.Add(-time.Hour))
	// Refund merchant lain tidak boleh ikut, walau lebih baru.
	insertRefundAt(t, pool, lain, insertInvoiceAt(t, pool, lain, "99.00", listBase), "succeeded", listBase.Add(time.Hour))

	slices.SortFunc(twins, func(a, b uuid.UUID) int { return -uuidCompare(a, b) })
	want := append(append([]uuid.UUID{newest}, twins...), oldest)

	all, err := repo.ListMerchantRefunds(t.Context(), toko, domain.PageFilter{Limit: 100})
	if err != nil {
		t.Fatalf("ListMerchantRefunds: %v", err)
	}
	if got := refundIDs(all); !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v (created_at, then id, descending)", got, want)
	}
	first := all[0]
	if first.Refund.MerchantID != toko || first.Refund.PaymentRequestID != invoice || first.Refund.Amount != 1000 ||
		first.Refund.Status != domain.RefundSucceeded || first.Refund.FailureCode != nil ||
		!first.Refund.CreatedAt.Equal(listBase) || first.PaymentDescription == nil || *first.PaymentDescription != "Kopi susu" {
		t.Errorf("first = %+v (description %v), want the succeeded Rp10,00 refund of toko for %q", first.Refund, first.PaymentDescription, "Kopi susu")
	}
	last := all[len(all)-1]
	if last.Refund.Status != domain.RefundFailed || last.Refund.FailureCode == nil ||
		*last.Refund.FailureCode != domain.RefundInsufficientMerchantBalance || last.PaymentDescription != nil {
		t.Errorf("last = %+v (description %v), want a failed refund with its failure code and no description", last.Refund, last.PaymentDescription)
	}

	// Halaman berukuran 2 memotong kelompok refund kembar di tengah, tanpa baris terlewat atau ganda.
	var paged []uuid.UUID
	var cursor *domain.Cursor
	for page := 0; page < 10; page++ {
		rows, err := repo.ListMerchantRefunds(t.Context(), toko, domain.PageFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		paged = append(paged, refundIDs(rows)...)
		if len(rows) < 2 {
			break
		}
		r := rows[len(rows)-1].Refund
		cursor = &domain.Cursor{CreatedAt: r.CreatedAt, ID: r.ID}
	}
	if !slices.Equal(paged, want) {
		t.Errorf("paged = %v, want %v", paged, want)
	}
}

// Limit 0 di SQL berarti "tanpa baris" dan tidak menghasilkan error, jadi bug pemanggil akan terlihat
// seperti daftar kosong. Repository menolaknya.
func TestListMerchantRefunds_InvalidLimit(t *testing.T) {
	repo := postgres.NewRefundRepository(testdb.New(t))

	for _, limit := range []int{0, -1} {
		if _, err := repo.ListMerchantRefunds(t.Context(), uuid.New(), domain.PageFilter{Limit: limit}); err == nil {
			t.Errorf("limit %d: err = nil, want an error", limit)
		}
	}
}

func TestListMerchantRefunds_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewRefundRepository(pool)
	pool.Close()

	if _, err := repo.ListMerchantRefunds(t.Context(), uuid.New(), domain.PageFilter{Limit: 1}); err == nil {
		t.Error("err = nil, want a database error")
	}
}

// insertRefundAt menulis refund dengan status dan created_at tertentu, sebesar amount invoice-nya.
// Ditulis lewat SQL langsung karena RefundPayment selalu memakai now() dan butuh invoice paid; tabel
// refunds sendiri tidak memeriksa status invoice.
func insertRefundAt(t *testing.T, pool *pgxpool.Pool, merchantID, invoiceID uuid.UUID, status string, createdAt time.Time) uuid.UUID {
	t.Helper()
	var failureCode *string
	if status == string(domain.RefundFailed) {
		failureCode = new(string(domain.RefundInsufficientMerchantBalance))
	}
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO refunds (payment_request_id, merchant_id, amount, status, failure_code, reference_id, created_at)
		SELECT id, $2, amount, $3, $4, $5, $6 FROM payment_requests WHERE id = $1
		RETURNING id`, invoiceID, merchantID, status, failureCode, uuid.New(), createdAt).Scan(&id)
	if err != nil {
		t.Fatalf("insert refund: %v", err)
	}
	return id
}

func refundIDs(rows []domain.MerchantRefund) []uuid.UUID {
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = r.Refund.ID
	}
	return out
}
