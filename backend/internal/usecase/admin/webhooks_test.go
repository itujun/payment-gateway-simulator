package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/keyset"
)

// fakeWebhooks mencatat filter atau ID kirim ulang yang diterima dan mengembalikan hasil yang diatur.
type fakeWebhooks struct {
	filter *domain.AdminWebhookFilter
	rows   []domain.AdminWebhook
	err    error

	retryID     *uuid.UUID
	retryResult domain.AdminWebhook
	retryErr    error
}

func (f *fakeWebhooks) RetryFailedWebhook(_ context.Context, id uuid.UUID) (domain.AdminWebhook, error) {
	f.retryID = &id
	return f.retryResult, f.retryErr
}

func (f *fakeWebhooks) ListAdminWebhooks(_ context.Context, filter domain.AdminWebhookFilter) ([]domain.AdminWebhook, error) {
	f.filter = &filter
	return f.rows, f.err
}

// webhooksAt membuat n event dengan created_at menurun, seperti urutan dari repository.
func webhooksAt(n int) []domain.AdminWebhook {
	base := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	rows := make([]domain.AdminWebhook, n)
	for i := range rows {
		rows[i] = domain.AdminWebhook{ID: uuid.New(), Status: domain.WebhookFailed, CreatedAt: base.Add(-time.Duration(i) * time.Minute)}
	}
	return rows
}

func TestListWebhooks(t *testing.T) {
	rows := webhooksAt(3)
	webhooks := &fakeWebhooks{rows: rows}
	merchantID := uuid.MustParse("019a0000-0000-7000-8000-0000000000b1")
	cursor := keyset.Encode(domain.Cursor{CreatedAt: time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC), ID: uuid.New()})

	page, err := NewService(activeAdmin(), nil, nil, webhooks, nil).ListWebhooks(context.Background(), ListWebhooksInput{
		AdminUserID: testAdminID, Status: "failed", MerchantID: merchantID.String(), Limit: "2", Cursor: cursor,
	})
	if err != nil {
		t.Fatalf("ListWebhooks: %v", err)
	}
	f := webhooks.filter
	if f == nil {
		t.Fatal("repository was not called")
	}
	if f.Status == nil || *f.Status != domain.WebhookFailed {
		t.Errorf("status = %v, want failed", f.Status)
	}
	if f.MerchantID == nil || *f.MerchantID != merchantID {
		t.Errorf("merchant = %v, want %s", f.MerchantID, merchantID)
	}
	wantCursor, _ := keyset.Decode(cursor)
	if f.Page.Limit != 3 || f.Page.Cursor == nil || *f.Page.Cursor != wantCursor {
		t.Errorf("limit = %d, cursor = %v, want 3 (2 + 1) and the decoded cursor", f.Page.Limit, f.Page.Cursor)
	}
	// Baris ketiga hanya penanda halaman berikutnya, tidak ikut dikembalikan.
	if len(page.Webhooks) != 2 || page.Webhooks[1].ID != rows[1].ID {
		t.Errorf("webhooks = %d, want the first 2 rows", len(page.Webhooks))
	}
	if want := keyset.Encode(domain.Cursor{CreatedAt: rows[1].CreatedAt, ID: rows[1].ID}); page.NextCursor != want {
		t.Errorf("next cursor = %q, want the position of the last returned row", page.NextCursor)
	}
}

func TestListWebhooks_Defaults(t *testing.T) {
	webhooks := &fakeWebhooks{rows: webhooksAt(2)}

	page, err := NewService(activeAdmin(), nil, nil, webhooks, nil).ListWebhooks(context.Background(), ListWebhooksInput{AdminUserID: testAdminID})
	if err != nil {
		t.Fatalf("ListWebhooks: %v", err)
	}
	if f := webhooks.filter; f.Status != nil || f.MerchantID != nil || f.Page.Cursor != nil || f.Page.Limit != keyset.DefaultLimit+1 {
		t.Errorf("filter = %+v, want every status and merchant, first page, default limit + 1", *f)
	}
	if len(page.Webhooks) != 2 || page.NextCursor != "" {
		t.Errorf("page = %d rows, cursor %q, want 2 and the last page", len(page.Webhooks), page.NextCursor)
	}
}

// Setiap status yang dikenal diterima apa adanya.
func TestListWebhooks_EveryStatus(t *testing.T) {
	for _, status := range []domain.WebhookStatus{domain.WebhookPending, domain.WebhookRetrying, domain.WebhookDelivered, domain.WebhookFailed} {
		webhooks := &fakeWebhooks{}
		_, err := NewService(activeAdmin(), nil, nil, webhooks, nil).ListWebhooks(context.Background(), ListWebhooksInput{
			AdminUserID: testAdminID, Status: string(status),
		})
		if err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		if f := webhooks.filter; f.Status == nil || *f.Status != status {
			t.Errorf("status %s reached the repository as %v", status, f.Status)
		}
	}
}

// Query yang tidak sah ditolak sebelum akun admin maupun outbox dibaca.
func TestListWebhooks_RejectsBeforeDatabase(t *testing.T) {
	tests := []struct {
		name    string
		in      ListWebhooksInput
		wantErr error
	}{
		{"unknown status", ListWebhooksInput{Status: "sent"}, ErrInvalidWebhookStatus},
		// Huruf besar tidak dinormalisasi: nilai status di API selalu huruf kecil.
		{"upper case status", ListWebhooksInput{Status: "FAILED"}, ErrInvalidWebhookStatus},
		{"merchant id not a uuid", ListWebhooksInput{MerchantID: "tokokopi"}, ErrInvalidOwnerID},
		{"limit too big", ListWebhooksInput{Limit: "101"}, domain.ErrInvalidPageLimit},
		{"broken cursor", ListWebhooksInput{Cursor: "bukan-cursor"}, domain.ErrInvalidCursor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			users, webhooks := activeAdmin(), &fakeWebhooks{}
			tt.in.AdminUserID = testAdminID

			_, err := NewService(users, nil, nil, webhooks, nil).ListWebhooks(context.Background(), tt.in)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if users.calls != 0 || webhooks.filter != nil {
				t.Errorf("database read (users %d, outbox %v), want none", users.calls, webhooks.filter != nil)
			}
		})
	}
}

func TestListWebhooks_AdminChecks(t *testing.T) {
	dbErr := errors.New("connection refused")
	tests := []struct {
		name    string
		users   *fakeUsers
		wantErr error
	}{
		{"admin deleted", &fakeUsers{}, domain.ErrUserNotFound},
		{"admin disabled", &fakeUsers{admin: &domain.User{ID: testAdminID, Role: domain.RoleAdmin}}, domain.ErrUserInactive},
		{"database down", &fakeUsers{err: dbErr}, dbErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			webhooks := &fakeWebhooks{rows: webhooksAt(1)}

			_, err := NewService(tt.users, nil, nil, webhooks, nil).ListWebhooks(context.Background(), ListWebhooksInput{AdminUserID: testAdminID})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if webhooks.filter != nil {
				t.Error("outbox was listed for an admin that failed the check")
			}
		})
	}
}

func TestListWebhooks_RepositoryError(t *testing.T) {
	dbErr := errors.New("connection refused")

	_, err := NewService(activeAdmin(), nil, nil, &fakeWebhooks{err: dbErr}, nil).ListWebhooks(context.Background(), ListWebhooksInput{AdminUserID: testAdminID})
	if !errors.Is(err, dbErr) {
		t.Errorf("err = %v, want %v", err, dbErr)
	}
}

var testWebhookID = uuid.MustParse("019a0000-0000-7000-8000-0000000000e1")

// countingNotifier menghitung berapa kali bel dibunyikan.
type countingNotifier struct{ calls int }

func (n *countingNotifier) Notify() { n.calls++ }

func TestRetryWebhook(t *testing.T) {
	want := domain.AdminWebhook{ID: testWebhookID, Status: domain.WebhookRetrying, AttemptCount: 5}
	webhooks, bell := &fakeWebhooks{retryResult: want}, &countingNotifier{}

	got, err := NewService(activeAdmin(), nil, nil, webhooks, bell).RetryWebhook(context.Background(), RetryWebhookInput{
		AdminUserID: testAdminID, WebhookID: testWebhookID,
	})
	if err != nil {
		t.Fatalf("RetryWebhook: %v", err)
	}
	if webhooks.retryID == nil || *webhooks.retryID != testWebhookID {
		t.Errorf("retried %v, want %s", webhooks.retryID, testWebhookID)
	}
	if got != want {
		t.Errorf("webhook = %+v, want %+v", got, want)
	}
	// Event sudah tersimpan retrying, jadi worker dibangunkan supaya tidak menunggu interval.
	if bell.calls != 1 {
		t.Errorf("notify calls = %d, want 1", bell.calls)
	}
}

// Tanpa notifier (test alur tanpa worker) kirim ulang tetap berhasil.
func TestRetryWebhook_WithoutNotifier(t *testing.T) {
	webhooks := &fakeWebhooks{retryResult: domain.AdminWebhook{ID: testWebhookID}}

	if _, err := NewService(activeAdmin(), nil, nil, webhooks, nil).RetryWebhook(context.Background(), RetryWebhookInput{
		AdminUserID: testAdminID, WebhookID: testWebhookID,
	}); err != nil {
		t.Fatalf("RetryWebhook: %v", err)
	}
}

func TestRetryWebhook_AdminChecks(t *testing.T) {
	dbErr := errors.New("connection refused")
	tests := []struct {
		name    string
		users   *fakeUsers
		wantErr error
	}{
		{"admin deleted", &fakeUsers{}, domain.ErrUserNotFound},
		{"admin disabled", &fakeUsers{admin: &domain.User{ID: testAdminID, Role: domain.RoleAdmin}}, domain.ErrUserInactive},
		{"database down", &fakeUsers{err: dbErr}, dbErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			webhooks, bell := &fakeWebhooks{}, &countingNotifier{}

			_, err := NewService(tt.users, nil, nil, webhooks, bell).RetryWebhook(context.Background(), RetryWebhookInput{
				AdminUserID: testAdminID, WebhookID: testWebhookID,
			})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if webhooks.retryID != nil || bell.calls != 0 {
				t.Errorf("retried %v, notify %d; want nothing for an admin that failed the check", webhooks.retryID, bell.calls)
			}
		})
	}
}

// Error repository diteruskan apa adanya, dan worker tidak dibangunkan karena tidak ada yang dijadwalkan.
func TestRetryWebhook_RepositoryErrors(t *testing.T) {
	dbErr := errors.New("connection refused")
	for _, repoErr := range []error{domain.ErrWebhookNotFound, domain.ErrWebhookNotRetryable, dbErr} {
		t.Run(repoErr.Error(), func(t *testing.T) {
			bell := &countingNotifier{}

			_, err := NewService(activeAdmin(), nil, nil, &fakeWebhooks{retryErr: repoErr}, bell).RetryWebhook(context.Background(), RetryWebhookInput{
				AdminUserID: testAdminID, WebhookID: testWebhookID,
			})
			if !errors.Is(err, repoErr) {
				t.Errorf("err = %v, want %v", err, repoErr)
			}
			if bell.calls != 0 {
				t.Errorf("notify calls = %d, want 0", bell.calls)
			}
		})
	}
}
