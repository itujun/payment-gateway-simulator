//go:build integration

package postgres_test

import (
	"context"
	"errors"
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

var _ domain.WebhookRepository = (*postgres.WebhookRepository)(nil)

// lease adalah lama event disembunyikan setelah diklaim, dipakai semua test di file ini.
const lease = 30 * time.Second

func TestClaimDueWebhooks(t *testing.T) {
	f := newWebhookFixture(t)
	now := f.now
	// Urutan tulis sengaja bukan urutan jatuh tempo, supaya ORDER BY benar-benar diuji.
	third := f.event(t, "pending", new(now)) // tepat jatuh tempo: next_retry_at <= now
	second := f.event(t, "retrying", new(now.Add(-2*time.Minute)))
	oldest := f.event(t, "pending", new(now.Add(-3*time.Minute)))
	f.event(t, "pending", new(now.Add(time.Minute)))
	f.event(t, "delivered", nil)
	f.event(t, "failed", nil)

	// Batch 2: dua yang paling lama, lengkap dengan data untuk dikirim.
	got := f.claim(t, now, 2)
	if ids := claimedIDs(got); !slices.Equal(ids, sortedIDs(oldest, second)) {
		t.Fatalf("claimed %v, want the two oldest %v", ids, sortedIDs(oldest, second))
	}
	first := got[slices.IndexFunc(got, func(c domain.ClaimedWebhook) bool { return c.ID == oldest })]
	want := domain.ClaimedWebhook{
		ID:                     oldest,
		MerchantID:             f.merchantID,
		PaymentRequestID:       f.invoiceOf(t, oldest),
		Type:                   domain.WebhookPaymentSucceeded,
		Data:                   []byte(`{"payment_id": "` + f.invoiceOf(t, oldest).String() + `"}`),
		TargetURL:              "https://toko.example/webhook",
		AttemptCount:           1,
		CreatedAt:              first.CreatedAt,
		WebhookSecretEncrypted: f.secret,
	}
	if !reflect.DeepEqual(first, want) {
		t.Errorf("claimed event =\n%+v\nwant\n%+v", first, want)
	}
	assertUTC(t, first.CreatedAt)
	// Klaim mengubah jadwal dan percobaan, tidak mengubah status.
	if row := f.row(t, oldest); row != "pending 1 lease now" {
		t.Errorf("claimed row = %q, want %q", row, "pending 1 lease now")
	}

	// Klaim berikutnya pada waktu yang sama: dua event tadi tersembunyi oleh lease-nya.
	if ids := claimedIDs(f.claim(t, now, 10)); !slices.Equal(ids, []uuid.UUID{third}) {
		t.Errorf("second claim = %v, want only %s", ids, third)
	}
	// Lease habis tanpa hasil tersimpan (worker mati): ketiganya diklaim ulang sebagai percobaan ke-2.
	again := f.claim(t, now.Add(lease), 10)
	if ids := claimedIDs(again); !slices.Equal(ids, sortedIDs(oldest, second, third)) {
		t.Errorf("claim after lease = %v, want %v", ids, sortedIDs(oldest, second, third))
	}
	for _, c := range again {
		if c.AttemptCount != 2 {
			t.Errorf("event %s attempt = %d, want 2", c.ID, c.AttemptCount)
		}
	}
}

// Event yang sedang dikunci worker lain dilewati tanpa menunggu, dan event dari checkout yang
// belum COMMIT tidak terlihat sama sekali.
func TestClaimDueWebhooks_SkipsLockedAndUncommitted(t *testing.T) {
	f := newWebhookFixture(t)
	locked := f.event(t, "pending", new(f.now.Add(-time.Minute)))
	free := f.event(t, "pending", new(f.now.Add(-time.Minute)))

	other, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = other.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := other.Exec(t.Context(), "SELECT 1 FROM webhook_logs WHERE id = $1 FOR NO KEY UPDATE", locked); err != nil {
		t.Fatalf("lock event: %v", err)
	}
	uncommitted := createPaymentRequest(t, f.pool, f.merchantID)
	_, err = other.Exec(t.Context(), `
		INSERT INTO webhook_logs (merchant_id, payment_request_id, event_type, payload, target_url, next_retry_at)
		VALUES ($1, $2, 'payment.succeeded', '{}', 'https://toko.example/webhook', $3)`,
		f.merchantID, uncommitted, f.now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("insert uncommitted event: %v", err)
	}

	// Tanpa SKIP LOCKED klaim akan menunggu transaction di atas; batas waktu membuatnya gagal.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got, err := f.repo.ClaimDueWebhooks(ctx, f.now, f.now.Add(lease), 10)
	if err != nil {
		t.Fatalf("ClaimDueWebhooks: %v", err)
	}
	if ids := claimedIDs(got); !slices.Equal(ids, []uuid.UUID{free}) {
		t.Errorf("claimed %v, want only the unlocked committed event %s", ids, free)
	}
}

// Delapan worker mengklaim bersamaan: setiap event dipegang tepat satu worker.
func TestClaimDueWebhooks_ConcurrentWorkers(t *testing.T) {
	f := newWebhookFixture(t)
	var all []uuid.UUID
	for range 20 {
		all = append(all, f.event(t, "pending", new(f.now.Add(-time.Minute))))
	}

	batches := make([][]domain.ClaimedWebhook, 8)
	errs := concurrently(t, f.pool, len(batches), func(i int) error {
		var err error
		batches[i], err = f.repo.ClaimDueWebhooks(t.Context(), f.now, f.now.Add(lease), 5)
		return err
	})
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
	// SKIP LOCKED boleh membuat worker mendapat kurang dari 5; sisanya diambil klaim berikutnya.
	batches = append(batches, f.claim(t, f.now, 100))

	var claimed []uuid.UUID
	for _, batch := range batches {
		for _, c := range batch {
			if c.AttemptCount != 1 {
				t.Errorf("event %s attempt = %d, want 1 (claimed twice?)", c.ID, c.AttemptCount)
			}
			claimed = append(claimed, c.ID)
		}
	}
	slices.SortFunc(claimed, uuidCompare)
	slices.SortFunc(all, uuidCompare)
	if !slices.Equal(claimed, all) {
		t.Errorf("claimed %d events %v\nwant each of the %d events exactly once", len(claimed), claimed, len(all))
	}
}

func TestClaimDueWebhooks_InvalidInput(t *testing.T) {
	f := newWebhookFixture(t)
	f.event(t, "pending", new(f.now.Add(-time.Minute)))

	for name, call := range map[string]func() error{
		"zero limit":        func() error { _, err := f.repo.ClaimDueWebhooks(t.Context(), f.now, f.now.Add(lease), 0); return err },
		"lease not ahead":   func() error { _, err := f.repo.ClaimDueWebhooks(t.Context(), f.now, f.now, 10); return err },
		"lease in the past": func() error { _, err := f.repo.ClaimDueWebhooks(t.Context(), f.now, f.now.Add(-lease), 10); return err },
	} {
		if err := call(); err == nil {
			t.Errorf("%s: err = nil, want an error", name)
		}
	}
	// Tidak ada yang terklaim oleh panggilan yang ditolak.
	if got := queryString(t, f.pool, "SELECT sum(attempt_count)::text FROM webhook_logs"); got != "0" {
		t.Errorf("attempts after rejected claims = %s, want 0", got)
	}
}

func TestSaveWebhookResult(t *testing.T) {
	tests := []struct {
		name string
		res  func(f webhookFixture, c domain.ClaimedWebhook) domain.WebhookAttemptResult
		want string // status, attempt, next_retry_at, delivered_at, response, last_error
	}{
		{"delivered", func(f webhookFixture, c domain.ClaimedWebhook) domain.WebhookAttemptResult {
			return domain.WebhookAttemptResult{ID: c.ID, AttemptCount: c.AttemptCount, Status: domain.WebhookDelivered,
				DeliveredAt: new(f.now.Add(time.Second)), ResponseStatusCode: new(200)}
		}, "delivered 1 - set 200 -"},
		{"retrying after HTTP 500", func(f webhookFixture, c domain.ClaimedWebhook) domain.WebhookAttemptResult {
			return domain.WebhookAttemptResult{ID: c.ID, AttemptCount: c.AttemptCount, Status: domain.WebhookRetrying,
				NextRetryAt: new(f.now.Add(time.Minute)), ResponseStatusCode: new(500), LastError: new("merchant answered HTTP 500")}
		}, "retrying 1 set - 500 merchant answered HTTP 500"},
		{"failed without a response", func(_ webhookFixture, c domain.ClaimedWebhook) domain.WebhookAttemptResult {
			return domain.WebhookAttemptResult{ID: c.ID, AttemptCount: c.AttemptCount, Status: domain.WebhookFailed,
				LastError: new("webhook target invalid")}
		}, "failed 1 - - - webhook target invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newWebhookFixture(t)
			f.event(t, "pending", new(f.now.Add(-time.Minute)))
			claimed := f.claim(t, f.now, 1)[0]

			if err := f.repo.SaveWebhookResult(t.Context(), tt.res(f, claimed)); err != nil {
				t.Fatalf("SaveWebhookResult: %v", err)
			}
			if got := f.result(t, claimed.ID); got != tt.want {
				t.Errorf("row = %q, want %q", got, tt.want)
			}
		})
	}
}

// Worker A melewati lease-nya, event diklaim ulang worker B. Hasil A ditolak, hasil B disimpan.
func TestSaveWebhookResult_LeaseLost(t *testing.T) {
	f := newWebhookFixture(t)
	f.event(t, "pending", new(f.now.Add(-time.Minute)))
	a := f.claim(t, f.now, 1)[0]
	b := f.claim(t, f.now.Add(lease), 1)[0]
	if a.ID != b.ID || b.AttemptCount != 2 {
		t.Fatalf("second claim = %s attempt %d, want %s attempt 2", b.ID, b.AttemptCount, a.ID)
	}
	delivered := func(c domain.ClaimedWebhook) domain.WebhookAttemptResult {
		return domain.WebhookAttemptResult{ID: c.ID, AttemptCount: c.AttemptCount, Status: domain.WebhookDelivered,
			DeliveredAt: new(f.now), ResponseStatusCode: new(200)}
	}

	if err := f.repo.SaveWebhookResult(t.Context(), delivered(a)); !errors.Is(err, domain.ErrWebhookLeaseLost) {
		t.Fatalf("save stale attempt err = %v, want ErrWebhookLeaseLost", err)
	}
	if got := f.result(t, a.ID); got != "pending 2 set - - -" {
		t.Errorf("row after stale save = %q, want it untouched", got)
	}
	if err := f.repo.SaveWebhookResult(t.Context(), delivered(b)); err != nil {
		t.Fatalf("save current attempt: %v", err)
	}
}

// Hasil yang tidak konsisten ditolak CHECK tabel sebagai error biasa, bukan lease hilang.
func TestSaveWebhookResult_Rejected(t *testing.T) {
	f := newWebhookFixture(t)
	f.event(t, "pending", new(f.now.Add(-time.Minute)))
	c := f.claim(t, f.now, 1)[0]

	for name, res := range map[string]domain.WebhookAttemptResult{
		"delivered without time":    {ID: c.ID, AttemptCount: c.AttemptCount, Status: domain.WebhookDelivered},
		"retrying without schedule": {ID: c.ID, AttemptCount: c.AttemptCount, Status: domain.WebhookRetrying},
		"unknown status":            {ID: c.ID, AttemptCount: c.AttemptCount, Status: "sent"},
		"status code out of range":  {ID: c.ID, AttemptCount: c.AttemptCount, Status: domain.WebhookFailed, ResponseStatusCode: new(1000)},
		"attempt zero":              {ID: c.ID, Status: domain.WebhookFailed},
	} {
		err := f.repo.SaveWebhookResult(t.Context(), res)
		if err == nil || errors.Is(err, domain.ErrWebhookLeaseLost) {
			t.Errorf("%s: err = %v, want a non-lease error", name, err)
		}
	}
	if got := f.result(t, c.ID); got != "pending 1 set - - -" {
		t.Errorf("row = %q, want it untouched", got)
	}
}

func TestClaimDueWebhooks_DatabaseDown(t *testing.T) {
	f := newWebhookFixture(t)
	f.pool.Close()

	if _, err := f.repo.ClaimDueWebhooks(t.Context(), f.now, f.now.Add(lease), 10); err == nil {
		t.Error("ClaimDueWebhooks err = nil, want a database error")
	}
}

// webhookFixture: satu merchant beserta secret terenkripsinya, dan jam test yang tetap.
type webhookFixture struct {
	pool       *pgxpool.Pool
	repo       *postgres.WebhookRepository
	merchantID uuid.UUID
	secret     string
	now        time.Time
}

func newWebhookFixture(t *testing.T) webhookFixture {
	t.Helper()
	pool := testdb.New(t)
	_, merchantID := ledgerOwners(t, pool)
	return webhookFixture{
		pool:       pool,
		repo:       postgres.NewWebhookRepository(pool),
		merchantID: merchantID,
		secret:     queryString(t, pool, "SELECT webhook_secret_encrypted FROM merchants WHERE id = $1", merchantID),
		// Mikrodetik, presisi TIMESTAMPTZ, supaya perbandingan waktu di database tepat.
		now: time.Now().UTC().Truncate(time.Microsecond),
	}
}

// event menulis event payment.succeeded untuk invoice baru dengan status dan jadwal tertentu.
func (f webhookFixture) event(t *testing.T, status string, nextRetryAt *time.Time) uuid.UUID {
	t.Helper()
	invoice := createPaymentRequest(t, f.pool, f.merchantID)
	var id uuid.UUID
	err := f.pool.QueryRow(t.Context(), `
		INSERT INTO webhook_logs (merchant_id, payment_request_id, event_type, payload, target_url,
			status, next_retry_at, delivered_at)
		VALUES ($1, $2, 'payment.succeeded', jsonb_build_object('payment_id', $2::uuid),
			'https://toko.example/webhook', $3, $4, CASE WHEN $3 = 'delivered' THEN now() END)
		RETURNING id`, f.merchantID, invoice, status, nextRetryAt).Scan(&id)
	if err != nil {
		t.Fatalf("insert %s event: %v", status, err)
	}
	return id
}

func (f webhookFixture) claim(t *testing.T, now time.Time, limit int) []domain.ClaimedWebhook {
	t.Helper()
	got, err := f.repo.ClaimDueWebhooks(t.Context(), now, now.Add(lease), limit)
	if err != nil {
		t.Fatalf("ClaimDueWebhooks: %v", err)
	}
	return got
}

func (f webhookFixture) invoiceOf(t *testing.T, id uuid.UUID) uuid.UUID {
	t.Helper()
	return uuid.MustParse(queryString(t, f.pool, "SELECT payment_request_id::text FROM webhook_logs WHERE id = $1", id))
}

// row meringkas kolom yang diubah klaim pertama: "lease" bila next_retry_at = now + lease, "now"
// bila last_attempted_at = now.
func (f webhookFixture) row(t *testing.T, id uuid.UUID) string {
	t.Helper()
	return queryString(t, f.pool, `
		SELECT concat_ws(' ', status, attempt_count,
			CASE WHEN next_retry_at = $2 THEN 'lease' ELSE next_retry_at::text END,
			CASE WHEN last_attempted_at = $3 THEN 'now' ELSE last_attempted_at::text END)
		FROM webhook_logs WHERE id = $1`, id, f.now.Add(lease), f.now)
}

// result meringkas kolom hasil percobaan; "set" untuk waktu yang terisi, "-" untuk NULL.
func (f webhookFixture) result(t *testing.T, id uuid.UUID) string {
	t.Helper()
	return queryString(t, f.pool, `
		SELECT concat_ws(' ', status, attempt_count,
			CASE WHEN next_retry_at IS NULL THEN '-' ELSE 'set' END,
			CASE WHEN delivered_at IS NULL THEN '-' ELSE 'set' END,
			coalesce(response_status_code::text, '-'), coalesce(last_error, '-'))
		FROM webhook_logs WHERE id = $1`, id)
}

// claimedIDs mengembalikan ID event yang diklaim, terurut. RETURNING tidak menjamin urutan.
func claimedIDs(claimed []domain.ClaimedWebhook) []uuid.UUID {
	ids := make([]uuid.UUID, len(claimed))
	for i, c := range claimed {
		ids[i] = c.ID
	}
	slices.SortFunc(ids, uuidCompare)
	return ids
}

func sortedIDs(ids ...uuid.UUID) []uuid.UUID {
	slices.SortFunc(ids, uuidCompare)
	return ids
}

func uuidCompare(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) }
