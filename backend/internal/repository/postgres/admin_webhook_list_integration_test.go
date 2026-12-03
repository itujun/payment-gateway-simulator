//go:build integration

package postgres_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

var _ domain.AdminWebhookRepository = (*postgres.WebhookRepository)(nil)

// adminWebhookFixture berisi event dua merchant dengan created_at yang diatur, termasuk dua event kembar.
type adminWebhookFixture struct {
	toko, warung uuid.UUID
	// Urutan lengkap yang diharapkan: created_at lalu id, menurun.
	tokoFailed, warungDelivered uuid.UUID // menit 0, kembar
	tokoRetrying                uuid.UUID // menit -1
	warungFailed                uuid.UUID // menit -2
	tokoPending                 uuid.UUID // menit -3
}

// all mengembalikan urutan lengkap; baris kembar diurutkan menurut id menurun.
func (f adminWebhookFixture) all() []uuid.UUID {
	twins := []uuid.UUID{f.tokoFailed, f.warungDelivered}
	if uuidCompare(f.tokoFailed, f.warungDelivered) < 0 {
		twins = []uuid.UUID{f.warungDelivered, f.tokoFailed}
	}
	return slices.Concat(twins, []uuid.UUID{f.tokoRetrying, f.warungFailed, f.tokoPending})
}

func newAdminWebhookFixture(t *testing.T, pool *pgxpool.Pool) adminWebhookFixture {
	t.Helper()
	var f adminWebhookFixture
	f.toko = merchantFor(t, pool, "toko")
	f.warung = merchantFor(t, pool, "warung")
	// newMerchant selalu memakai nama TokoKopi; nama kedua dibedakan supaya JOIN ke merchant yang benar terlihat.
	if _, err := pool.Exec(t.Context(), "UPDATE merchants SET business_name = 'WarungNasi' WHERE id = $1", f.warung); err != nil {
		t.Fatalf("rename merchant: %v", err)
	}

	at := func(m int) time.Time { return listBase.Add(time.Duration(m) * time.Minute) }
	f.tokoPending = insertWebhookAt(t, pool, f.toko, "pending", at(-3))
	f.warungFailed = insertWebhookAt(t, pool, f.warung, "failed", at(-2))
	f.tokoRetrying = insertWebhookAt(t, pool, f.toko, "retrying", at(-1))
	f.warungDelivered = insertWebhookAt(t, pool, f.warung, "delivered", at(0))
	f.tokoFailed = insertWebhookAt(t, pool, f.toko, "failed", at(0))
	return f
}

func TestListAdminWebhooks(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWebhookRepository(pool)
	f := newAdminWebhookFixture(t, pool)

	// Satu baris per halaman, jadi setiap baris menjadi batas halaman: baris kembar di menit 0 tidak
	// boleh terlewat atau dobel walau keduanya terpisah halaman.
	var got []uuid.UUID
	page := domain.PageFilter{Limit: 1}
	for {
		rows, err := repo.ListAdminWebhooks(t.Context(), domain.AdminWebhookFilter{Page: page})
		if err != nil {
			t.Fatalf("ListAdminWebhooks: %v", err)
		}
		got = append(got, adminWebhookIDs(rows)...)
		if len(rows) < page.Limit {
			break
		}
		last := rows[len(rows)-1]
		page.Cursor = &domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if want := f.all(); !slices.Equal(got, want) {
		t.Errorf("pages = %v\nwant    %v", got, want)
	}
}

// Satu event failed dibaca lengkap: setiap kolom sampai ke field yang benar, waktu dalam UTC, dan
// nama merchant dari JOIN.
func TestListAdminWebhooks_Fields(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWebhookRepository(pool)
	f := newAdminWebhookFixture(t, pool)
	attempted := listBase.Add(time.Hour)
	if _, err := pool.Exec(t.Context(), `
		UPDATE webhook_logs SET attempt_count = 5, last_attempted_at = $2, response_status_code = 500,
			last_error = 'merchant answered HTTP 500'
		WHERE id = $1`, f.warungFailed, attempted); err != nil {
		t.Fatalf("fill attempt: %v", err)
	}

	rows, err := repo.ListAdminWebhooks(t.Context(), domain.AdminWebhookFilter{
		MerchantID: &f.warung, Status: new(domain.WebhookFailed), Page: domain.PageFilter{Limit: 10},
	})
	if err != nil {
		t.Fatalf("ListAdminWebhooks: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %v, want only %s", adminWebhookIDs(rows), f.warungFailed)
	}
	got := rows[0]
	want := domain.AdminWebhook{
		ID:                 f.warungFailed,
		MerchantID:         f.warung,
		MerchantName:       "WarungNasi",
		PaymentRequestID:   got.PaymentRequestID,
		Type:               domain.WebhookPaymentSucceeded,
		TargetURL:          "https://toko.example/webhook",
		Status:             domain.WebhookFailed,
		AttemptCount:       5,
		LastAttemptedAt:    &attempted,
		ResponseStatusCode: new(500),
		LastError:          new("merchant answered HTTP 500"),
		CreatedAt:          listBase.Add(-2 * time.Minute),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("webhook =\n%+v\nwant\n%+v", got, want)
	}
	if invoice := queryString(t, pool, "SELECT payment_request_id::text FROM webhook_logs WHERE id = $1", f.warungFailed); got.PaymentRequestID.String() != invoice {
		t.Errorf("payment request = %s, want %s", got.PaymentRequestID, invoice)
	}
	assertUTC(t, got.CreatedAt)
	assertUTC(t, *got.LastAttemptedAt)
}

// Event pending membawa jadwal, event delivered membawa waktu terkirim; keduanya dalam UTC.
func TestListAdminWebhooks_ScheduleAndDelivery(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWebhookRepository(pool)
	f := newAdminWebhookFixture(t, pool)

	rows, err := repo.ListAdminWebhooks(t.Context(), domain.AdminWebhookFilter{Page: domain.PageFilter{Limit: 10}})
	if err != nil {
		t.Fatalf("ListAdminWebhooks: %v", err)
	}
	byID := map[uuid.UUID]domain.AdminWebhook{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	pending, delivered := byID[f.tokoPending], byID[f.warungDelivered]
	if pending.NextRetryAt == nil || !pending.NextRetryAt.Equal(listBase) || pending.DeliveredAt != nil {
		t.Errorf("pending: next retry %v, delivered %v; want %v and nil", pending.NextRetryAt, pending.DeliveredAt, listBase)
	} else {
		assertUTC(t, *pending.NextRetryAt)
	}
	if delivered.DeliveredAt == nil || delivered.NextRetryAt != nil {
		t.Errorf("delivered: next retry %v, delivered %v; want nil and a time", delivered.NextRetryAt, delivered.DeliveredAt)
	} else {
		assertUTC(t, *delivered.DeliveredAt)
	}
	if pending.ResponseStatusCode != nil || pending.LastError != nil || pending.LastAttemptedAt != nil {
		t.Errorf("pending without attempts: code %v, error %v, attempted %v; want all nil",
			pending.ResponseStatusCode, pending.LastError, pending.LastAttemptedAt)
	}
}

func TestListAdminWebhooks_Filters(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWebhookRepository(pool)
	f := newAdminWebhookFixture(t, pool)
	unknown := uuid.New()

	tests := []struct {
		name   string
		filter domain.AdminWebhookFilter
		want   []uuid.UUID
	}{
		{"failed only", domain.AdminWebhookFilter{Status: new(domain.WebhookFailed)},
			[]uuid.UUID{f.tokoFailed, f.warungFailed}},
		{"one merchant", domain.AdminWebhookFilter{MerchantID: &f.toko},
			[]uuid.UUID{f.tokoFailed, f.tokoRetrying, f.tokoPending}},
		{"merchant and status", domain.AdminWebhookFilter{MerchantID: &f.warung, Status: new(domain.WebhookDelivered)},
			[]uuid.UUID{f.warungDelivered}},
		{"unknown merchant", domain.AdminWebhookFilter{MerchantID: &unknown}, nil},
		// Cursor di baris kembar menit 0: hanya kembarannya yang id-nya lebih kecil, lalu baris yang lebih lama.
		{"after the first row", domain.AdminWebhookFilter{Page: domain.PageFilter{
			Cursor: &domain.Cursor{CreatedAt: listBase, ID: f.all()[0]},
		}}, f.all()[1:]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter := tt.filter
			filter.Page.Limit = 100
			rows, err := repo.ListAdminWebhooks(t.Context(), filter)
			if err != nil {
				t.Fatalf("ListAdminWebhooks: %v", err)
			}
			if got := adminWebhookIDs(rows); !slices.Equal(got, tt.want) {
				t.Errorf("ids = %v\nwant  %v", got, tt.want)
			}
		})
	}
}

// Index ini yang membuat daftar tanpa filter merchant tidak mengurutkan seluruh outbox di setiap
// halaman. Hasil query tetap benar tanpa index, jadi definisinya dicek langsung.
func TestWebhookLogs_CreatedAtIndex(t *testing.T) {
	pool := testdb.New(t)
	want := "CREATE INDEX idx_webhook_logs_created_at ON public.webhook_logs USING btree (created_at DESC, id DESC)"
	got := queryString(t, pool, "SELECT indexdef FROM pg_indexes WHERE indexname = 'idx_webhook_logs_created_at'")
	if got != want {
		t.Errorf("indexdef = %q\nwant %q", got, want)
	}
}

// Limit 0 di SQL berarti "tanpa baris" dan tidak menghasilkan error, jadi bug pemanggil akan terlihat
// seperti daftar kosong. Repository menolaknya.
func TestListAdminWebhooks_InvalidLimit(t *testing.T) {
	repo := postgres.NewWebhookRepository(testdb.New(t))

	for _, limit := range []int{0, -1} {
		if _, err := repo.ListAdminWebhooks(t.Context(), domain.AdminWebhookFilter{Page: domain.PageFilter{Limit: limit}}); err == nil {
			t.Errorf("limit %d: err = nil, want an error", limit)
		}
	}
}

func TestListAdminWebhooks_DatabaseDown(t *testing.T) {
	pool := testdb.New(t)
	repo := postgres.NewWebhookRepository(pool)
	pool.Close()

	if _, err := repo.ListAdminWebhooks(t.Context(), domain.AdminWebhookFilter{Page: domain.PageFilter{Limit: 1}}); err == nil {
		t.Error("err = nil, want a database error")
	}
}

// insertWebhookAt menulis event payment.succeeded untuk invoice baru milik merchant, dengan status dan
// created_at tertentu. Event pending/retrying dijadwalkan pada listBase, event delivered diberi waktu
// terkirim, sesuai CHECK tabel. Ditulis lewat SQL langsung karena kode aplikasi selalu memakai now().
func insertWebhookAt(t *testing.T, pool *pgxpool.Pool, merchantID uuid.UUID, status string, createdAt time.Time) uuid.UUID {
	t.Helper()
	invoice := createPaymentRequest(t, pool, merchantID)
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO webhook_logs (merchant_id, payment_request_id, event_type, payload, target_url,
			status, next_retry_at, delivered_at, created_at)
		VALUES ($1, $2, 'payment.succeeded', '{}', 'https://toko.example/webhook', $3,
			CASE WHEN $3 IN ('pending', 'retrying') THEN $5::timestamptz END,
			CASE WHEN $3 = 'delivered' THEN $4::timestamptz END, $4)
		RETURNING id`, merchantID, invoice, status, createdAt, listBase).Scan(&id)
	if err != nil {
		t.Fatalf("insert %s webhook: %v", status, err)
	}
	return id
}

func adminWebhookIDs(rows []domain.AdminWebhook) []uuid.UUID {
	var out []uuid.UUID
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}
