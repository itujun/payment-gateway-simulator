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

var listBase = time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)

func TestListMerchantPaymentRequests(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	toko := merchantFor(t, pool, "toko")
	lain := merchantFor(t, pool, "lain")

	// Tiga invoice punya created_at kembar, supaya urutan id ikut diuji.
	newest := insertInvoiceAt(t, pool, toko, "10.00", listBase)
	var twins []uuid.UUID
	for range 3 {
		twins = append(twins, insertInvoiceAt(t, pool, toko, "20.00", listBase.Add(-time.Minute)))
	}
	oldest := insertInvoiceAt(t, pool, toko, "30.00", listBase.Add(-time.Hour))
	// Invoice merchant lain tidak boleh ikut, walau lebih baru.
	insertInvoiceAt(t, pool, lain, "99.00", listBase.Add(time.Hour))

	slices.SortFunc(twins, func(a, b uuid.UUID) int { return -uuidCompare(a, b) })
	want := append(append([]uuid.UUID{newest}, twins...), oldest)

	all, err := repo.ListMerchantPaymentRequests(t.Context(), toko, domain.PageFilter{Limit: 100})
	if err != nil {
		t.Fatalf("ListMerchantPaymentRequests: %v", err)
	}
	if got := invoiceIDs(all); !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v (created_at, then id, descending)", got, want)
	}
	first := all[0].Invoice
	if first.MerchantID != toko || first.Amount != 1000 || first.Status != domain.PaymentRequestPending ||
		!first.CreatedAt.Equal(listBase) || first.CallbackURL != "https://toko.example/webhook" {
		t.Errorf("first invoice = %+v, want the pending Rp10,00 invoice of toko created at %v", first, listBase)
	}

	// Halaman berukuran 2 memotong kelompok invoice kembar di tengah, tanpa baris terlewat atau ganda.
	var paged []uuid.UUID
	var cursor *domain.Cursor
	for page := 0; page < 10; page++ {
		rows, err := repo.ListMerchantPaymentRequests(t.Context(), toko, domain.PageFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		paged = append(paged, invoiceIDs(rows)...)
		if len(rows) < 2 {
			break
		}
		last := rows[len(rows)-1].Invoice
		cursor = &domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if !slices.Equal(paged, want) {
		t.Errorf("paged = %v, want %v", paged, want)
	}
}

// Event terbaru per invoice: refund setelah pembayaran, id sebagai pemutus seri, dan invoice tanpa
// event menjadi nil. Event invoice lain tidak tertukar.
func TestListMerchantPaymentRequests_LatestWebhook(t *testing.T) {
	pool := testdb.New(t)
	toko := merchantFor(t, pool, "toko")

	refunded := insertInvoiceAt(t, pool, toko, "10.00", listBase)
	paid := insertInvoiceAt(t, pool, toko, "20.00", listBase.Add(-time.Minute))
	unpaid := insertInvoiceAt(t, pool, toko, "30.00", listBase.Add(-2*time.Minute))

	// refunded: payment.succeeded satu menit lebih dulu, lalu dua refund.failed di detik yang sama.
	// Yang terbaru adalah refund kedua (id UUIDv7 lebih besar), sedang dicoba lagi.
	payment := insertWebhookLog(t, pool, toko, refunded, domain.WebhookPaymentSucceeded)
	refundA := insertWebhookLog(t, pool, toko, refunded, domain.WebhookRefundFailed)
	refundB := insertWebhookLog(t, pool, toko, refunded, domain.WebhookRefundFailed)
	exec(t, pool, "UPDATE webhook_logs SET created_at = $2 WHERE id = $1", payment, listBase.Add(-time.Minute))
	exec(t, pool, "UPDATE webhook_logs SET created_at = $3 WHERE id IN ($1, $2)", refundA, refundB, listBase)
	exec(t, pool, "UPDATE webhook_logs SET status = 'retrying', attempt_count = 2 WHERE id = $1", refundB)
	// paid: satu event yang sudah terkirim.
	delivered := insertWebhookLog(t, pool, toko, paid, domain.WebhookPaymentSucceeded)
	exec(t, pool, `UPDATE webhook_logs SET status = 'delivered', attempt_count = 1, next_retry_at = NULL,
		delivered_at = now() WHERE id = $1`, delivered)

	wants := []*domain.WebhookSummary{
		{EventType: domain.WebhookRefundFailed, Status: domain.WebhookRetrying, AttemptCount: 2},
		{EventType: domain.WebhookPaymentSucceeded, Status: domain.WebhookDelivered, AttemptCount: 1},
		nil,
	}
	// Tanpa index scan, urutan event hanya ditentukan ORDER BY: index sudah urut id DESC, jadi dengan
	// index saja ORDER BY tanpa id tetap terlihat benar (uji mutasi T2.16b-1).
	for name, p := range map[string]*pgxpool.Pool{"with indexes": pool, "without index scans": withoutIndexScans(t, pool)} {
		t.Run(name, func(t *testing.T) {
			rows, err := postgres.NewPaymentRequestRepository(p).ListMerchantPaymentRequests(t.Context(), toko, domain.PageFilter{Limit: 10})
			if err != nil {
				t.Fatalf("ListMerchantPaymentRequests: %v", err)
			}
			if got := invoiceIDs(rows); !slices.Equal(got, []uuid.UUID{refunded, paid, unpaid}) {
				t.Fatalf("order = %v, want refunded, paid, unpaid", got)
			}
			for i, want := range wants {
				got := rows[i].LatestWebhook
				if (got == nil) != (want == nil) || got != nil && *got != *want {
					t.Errorf("invoice %d latest webhook = %+v, want %+v", i, got, want)
				}
			}
		})
	}
}

// Index ini yang membuat pencarian event terbaru per invoice tidak membaca seluruh webhook_logs
// (dibuktikan dengan EXPLAIN saat T2.16b-1). Hasil query tetap benar tanpa index, jadi definisinya
// dicek langsung.
func TestWebhookLogs_PaymentRequestIndex(t *testing.T) {
	pool := testdb.New(t)
	want := "CREATE INDEX idx_webhook_logs_payment_request ON public.webhook_logs " +
		"USING btree (payment_request_id, created_at DESC, id DESC)"
	got := queryString(t, pool, "SELECT indexdef FROM pg_indexes WHERE indexname = 'idx_webhook_logs_payment_request'")
	if got != want {
		t.Errorf("indexdef = %q\nwant %q", got, want)
	}
}

// Limit 0 di SQL berarti "tanpa baris" dan tidak menghasilkan error, jadi bug pemanggil akan terlihat
// seperti daftar kosong. Repository menolaknya.
func TestListMerchantPaymentRequests_InvalidLimit(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)

	for _, limit := range []int{0, -1} {
		if _, err := repo.ListMerchantPaymentRequests(t.Context(), uuid.New(), domain.PageFilter{Limit: limit}); err == nil {
			t.Errorf("limit %d: err = nil, want an error", limit)
		}
	}
}

func TestListMerchantPaymentRequests_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewPaymentRequestRepository(pool)
	pool.Close()

	if _, err := repo.ListMerchantPaymentRequests(t.Context(), uuid.New(), domain.PageFilter{Limit: 1}); err == nil {
		t.Error("err = nil, want a database error")
	}
}

// merchantFor membuat akun merchant dan mengembalikan ID merchant-nya.
func merchantFor(t *testing.T, pool *pgxpool.Pool, key string) uuid.UUID {
	t.Helper()
	_, merchant, err := postgres.NewUserRepository(pool).CreateUserWithMerchant(
		t.Context(), key+"@example.com", "hash", newMerchant(key))
	if err != nil {
		t.Fatalf("CreateUserWithMerchant(%s): %v", key, err)
	}
	return merchant.ID
}

// insertInvoiceAt menulis invoice pending dengan created_at tertentu, berlaku satu jam. Ditulis lewat
// SQL langsung karena kode aplikasi selalu memakai now().
func insertInvoiceAt(t *testing.T, pool *pgxpool.Pool, merchantID uuid.UUID, amount string, createdAt time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO payment_requests (merchant_id, amount, callback_url, created_at, expires_at)
		VALUES ($1, $2::numeric, 'https://toko.example/webhook', $3, $3::timestamptz + interval '1 hour')
		RETURNING id`, merchantID, amount, createdAt).Scan(&id)
	if err != nil {
		t.Fatalf("insert invoice: %v", err)
	}
	return id
}

func invoiceIDs(rows []domain.MerchantPaymentRequest) []uuid.UUID {
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = r.Invoice.ID
	}
	return out
}
