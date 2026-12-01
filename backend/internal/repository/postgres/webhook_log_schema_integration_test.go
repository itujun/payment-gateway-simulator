//go:build integration

package postgres_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Aturan tabel webhook_logs diuji lewat SQL langsung, supaya setiap constraint bisa dicoba dengan
// nilai yang belum pernah ditulis repository (mis. status delivered sebelum worker ada).

func TestWebhookLogs_Constraints(t *testing.T) {
	pool := testdb.New(t)
	_, merchantID := ledgerOwners(t, pool)
	invoiceID := createPaymentRequest(t, pool, merchantID)
	unknown := uuid.New()

	// row adalah baris sah; tiap kasus mengubah satu hal darinya. scheduled dan delivered true
	// mengisi next_retry_at dan delivered_at dengan now().
	type row struct {
		merchantID, invoiceID     uuid.UUID
		eventType, status, target string
		payload                   string
		attempts                  int
		scheduled, delivered      bool
	}
	valid := func() row {
		return row{
			merchantID: merchantID, invoiceID: invoiceID,
			eventType: string(domain.WebhookRefundFailed), status: "pending", target: "https://toko.example/webhook",
			payload: `{"payment_id": "x"}`, scheduled: true,
		}
	}
	final := func(r *row, status string) { r.status, r.scheduled = status, false }

	tests := []struct {
		name       string
		edit       func(*row)
		code       string // SQLSTATE; kosong berarti INSERT harus berhasil
		constraint string
	}{
		{name: "pending", edit: func(*row) {}},
		// Setiap jenis event di domain harus diterima CHECK kolom event_type.
		{name: "refund.succeeded", edit: func(r *row) { r.eventType = string(domain.WebhookRefundSucceeded) }},
		{name: "payment.succeeded", edit: func(r *row) { r.eventType = string(domain.WebhookPaymentSucceeded) }},
		{name: "retrying", edit: func(r *row) { r.status, r.attempts = "retrying", 1 }},
		{name: "delivered", edit: func(r *row) { final(r, "delivered"); r.delivered = true }},
		{name: "failed", edit: func(r *row) { final(r, "failed") }},
		{name: "unknown event type", edit: func(r *row) { r.eventType = "payment.created" }, code: "23514", constraint: "webhook_logs_event_type_check"},
		{name: "unknown status", edit: func(r *row) { final(r, "sent") }, code: "23514", constraint: "webhook_logs_status_check"},
		{name: "pending without schedule", edit: func(r *row) { r.scheduled = false }, code: "23514", constraint: "chk_webhook_logs_schedule"},
		{name: "failed with schedule", edit: func(r *row) { r.status = "failed" }, code: "23514", constraint: "chk_webhook_logs_schedule"},
		{name: "delivered without time", edit: func(r *row) { final(r, "delivered") }, code: "23514", constraint: "chk_webhook_logs_delivered"},
		{name: "failed with delivered time", edit: func(r *row) { final(r, "failed"); r.delivered = true }, code: "23514", constraint: "chk_webhook_logs_delivered"},
		{name: "payload array", edit: func(r *row) { r.payload = `[1, 2]` }, code: "23514", constraint: "webhook_logs_payload_check"},
		{name: "payload string", edit: func(r *row) { r.payload = `"paid"` }, code: "23514", constraint: "webhook_logs_payload_check"},
		{name: "empty target", edit: func(r *row) { r.target = "" }, code: "23514", constraint: "webhook_logs_target_url_check"},
		{name: "negative attempts", edit: func(r *row) { r.attempts = -1 }, code: "23514", constraint: "webhook_logs_attempt_count_check"},
		{name: "unknown merchant", edit: func(r *row) { r.merchantID = unknown }, code: "23503", constraint: "webhook_logs_merchant_id_fkey"},
		{name: "unknown invoice", edit: func(r *row) { r.invoiceID = unknown }, code: "23503", constraint: "webhook_logs_payment_request_id_fkey"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := valid()
			tt.edit(&r)
			_, err := pool.Exec(t.Context(), `
				INSERT INTO webhook_logs (merchant_id, payment_request_id, event_type, payload, target_url,
					status, attempt_count, next_retry_at, delivered_at)
				VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, CASE WHEN $8::bool THEN now() END, CASE WHEN $9::bool THEN now() END)`,
				r.merchantID, r.invoiceID, r.eventType, r.payload, r.target, r.status, r.attempts, r.scheduled, r.delivered)
			assertPgError(t, err, tt.code, tt.constraint)
		})
	}
}

// Event baru cukup diisi lima kolom: id, status pending, dan jadwal "sekarang" datang dari default.
func TestWebhookLogs_Defaults(t *testing.T) {
	pool := testdb.New(t)
	_, merchantID := ledgerOwners(t, pool)
	invoiceID := createPaymentRequest(t, pool, merchantID)

	id := insertWebhookLog(t, pool, merchantID, invoiceID, domain.WebhookPaymentSucceeded)

	// Langsung jatuh tempo: jadwalnya sama dengan waktu dibuat (now() yang sama di satu statement).
	// Kolom hasil percobaan masih kosong.
	got := queryString(t, pool, `
		SELECT concat_ws(' ', status, attempt_count, uuid_extract_version(id),
			next_retry_at = created_at,
			num_nulls(last_attempted_at, response_status_code, last_error, delivered_at))
		FROM webhook_logs WHERE id = $1`, id)
	if want := "pending 0 7 t 4"; got != want {
		t.Errorf("status, attempts, uuid version, due at creation, empty attempt columns = %q, want %q", got, want)
	}
}

// Satu invoice punya paling banyak satu event payment.succeeded. Event refund untuk invoice yang
// sama tidak dibatasi, dan invoice lain tidak terpengaruh.
func TestWebhookLogs_OnePaymentSucceededPerInvoice(t *testing.T) {
	pool := testdb.New(t)
	_, merchantID := ledgerOwners(t, pool)
	invoiceID := createPaymentRequest(t, pool, merchantID)
	other := createPaymentRequest(t, pool, merchantID)

	insertWebhookLog(t, pool, merchantID, invoiceID, domain.WebhookPaymentSucceeded)
	_, err := pool.Exec(t.Context(), `
		INSERT INTO webhook_logs (merchant_id, payment_request_id, event_type, payload, target_url)
		VALUES ($1, $2, 'payment.succeeded', '{}', 'https://toko.example/webhook')`, merchantID, invoiceID)
	assertPgError(t, err, "23505", "uq_webhook_logs_payment_succeeded")

	insertWebhookLog(t, pool, merchantID, invoiceID, domain.WebhookRefundFailed)
	insertWebhookLog(t, pool, merchantID, invoiceID, domain.WebhookRefundFailed)
	insertWebhookLog(t, pool, merchantID, other, domain.WebhookPaymentSucceeded)
}

// insertWebhookLog menulis event baru seperti outbox (hanya kolom wajib) dan mengembalikan ID-nya.
func insertWebhookLog(t *testing.T, pool *pgxpool.Pool, merchantID, invoiceID uuid.UUID, typ domain.WebhookEventType) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(t.Context(), `
		INSERT INTO webhook_logs (merchant_id, payment_request_id, event_type, payload, target_url)
		VALUES ($1, $2, $3, '{}', 'https://toko.example/webhook')
		RETURNING id`, merchantID, invoiceID, string(typ)).Scan(&id)
	if err != nil {
		t.Fatalf("insert %s webhook log: %v", typ, err)
	}
	return id
}
