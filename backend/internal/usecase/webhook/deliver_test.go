package webhook

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhookevent"
	"github.com/itujun/payment-gateway-simulator/backend/internal/webhooksig"
)

var testNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

const (
	testSecret      = "whsec_test"
	testLease       = 20 * time.Second
	testMaxAttempts = 5
	testRetryBase   = time.Minute
)

func TestDeliverDue_SendsSignedEnvelope(t *testing.T) {
	event := newEvent(1)
	svc, repo, sender := newTestService(event)

	n, err := svc.DeliverDue(t.Context(), 10, 3)
	if err != nil || n != 1 {
		t.Fatalf("DeliverDue = %d, %v; want 1, nil", n, err)
	}
	if want := (claimCall{now: testNow, leaseUntil: testNow.Add(testLease), limit: 10}); repo.claims[0] != want {
		t.Errorf("claim = %+v, want %+v", repo.claims[0], want)
	}

	req := sender.only(t)
	wantBody, _ := webhookevent.Envelope(event.ID, event.Type, event.CreatedAt, event.Data)
	if req.url != event.TargetURL || string(req.body) != string(wantBody) {
		t.Errorf("sent %s %s, want %s %s", req.url, req.body, event.TargetURL, wantBody)
	}
	// Merchant bisa memeriksa tanda tangan dengan secret-nya; ID dan jenis event ada di header.
	if err := webhooksig.Verify(testSecret, req.header.Get(webhooksig.Header), req.body, testNow, time.Minute); err != nil {
		t.Errorf("signature does not verify: %v", err)
	}
	if got := req.header.Get(webhookevent.HeaderEventID); got != event.ID.String() {
		t.Errorf("%s = %q, want %s", webhookevent.HeaderEventID, got, event.ID)
	}
	if got := req.header.Get(webhookevent.HeaderEventType); got != "payment.succeeded" {
		t.Errorf("%s = %q, want payment.succeeded", webhookevent.HeaderEventType, got)
	}

	want := domain.WebhookAttemptResult{ID: event.ID, AttemptCount: 1, Status: domain.WebhookDelivered,
		DeliveredAt: new(testNow), ResponseStatusCode: new(200)}
	assertSaved(t, repo, want)
}

// Jawaban merchant → hasil yang disimpan. Hanya 2xx yang terkirim; tujuan yang diblokir gagal
// permanen; selain itu dicoba lagi dengan backoff. Percobaan ke-3 gagal: jeda RetryBase·2² = 4 menit
// (jitter netral di test).
func TestDeliverDue_Outcomes(t *testing.T) {
	blocked := fmt.Errorf("send webhook to toko.example: %w: address blocked", domain.ErrWebhookTargetInvalid)
	timeout := errors.New("send webhook to toko.example: context deadline exceeded")
	retry := new(testNow.Add(4 * time.Minute))
	tests := []struct {
		name   string
		status int
		err    error
		want   domain.WebhookAttemptResult // tanpa ID dan AttemptCount
	}{
		{"200", 200, nil, domain.WebhookAttemptResult{Status: domain.WebhookDelivered, DeliveredAt: new(testNow), ResponseStatusCode: new(200)}},
		{"204", 204, nil, domain.WebhookAttemptResult{Status: domain.WebhookDelivered, DeliveredAt: new(testNow), ResponseStatusCode: new(204)}},
		{"302 is not followed", 302, nil, domain.WebhookAttemptResult{Status: domain.WebhookRetrying, NextRetryAt: retry, ResponseStatusCode: new(302), LastError: new("merchant answered HTTP 302")}},
		{"404", 404, nil, domain.WebhookAttemptResult{Status: domain.WebhookRetrying, NextRetryAt: retry, ResponseStatusCode: new(404), LastError: new("merchant answered HTTP 404")}},
		{"500", 500, nil, domain.WebhookAttemptResult{Status: domain.WebhookRetrying, NextRetryAt: retry, ResponseStatusCode: new(500), LastError: new("merchant answered HTTP 500")}},
		{"timeout", 0, timeout, domain.WebhookAttemptResult{Status: domain.WebhookRetrying, NextRetryAt: retry, LastError: new(timeout.Error())}},
		{"blocked address", 0, blocked, domain.WebhookAttemptResult{Status: domain.WebhookFailed, LastError: new(blocked.Error())}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event := newEvent(3)
			svc, repo, sender := newTestService(event)
			sender.reply = func(string) (int, error) { return tt.status, tt.err }

			if _, err := svc.DeliverDue(t.Context(), 10, 1); err != nil {
				t.Fatalf("DeliverDue: %v", err)
			}
			want := tt.want
			want.ID, want.AttemptCount = event.ID, 3
			assertSaved(t, repo, want)
		})
	}
}

// Percobaan ke-MaxAttempts yang gagal menyerah: failed, tanpa jadwal, alasan terakhir tetap dicatat.
// Event yang diklaim lagi setelah melewati batas (worker mati di percobaan terakhir) juga failed.
func TestDeliverDue_LastAttemptFails(t *testing.T) {
	timeout := errors.New("send webhook to toko.example: context deadline exceeded")
	tests := []struct {
		name    string
		attempt int
		status  int
		err     error
		want    domain.WebhookAttemptResult // tanpa ID dan AttemptCount
	}{
		{"500 on the last attempt", testMaxAttempts, 500, nil, domain.WebhookAttemptResult{Status: domain.WebhookFailed, ResponseStatusCode: new(500), LastError: new("merchant answered HTTP 500")}},
		{"timeout on the last attempt", testMaxAttempts, 0, timeout, domain.WebhookAttemptResult{Status: domain.WebhookFailed, LastError: new(timeout.Error())}},
		{"past the last attempt", testMaxAttempts + 1, 503, nil, domain.WebhookAttemptResult{Status: domain.WebhookFailed, ResponseStatusCode: new(503), LastError: new("merchant answered HTTP 503")}},
		{"200 on the last attempt still delivers", testMaxAttempts, 200, nil, domain.WebhookAttemptResult{Status: domain.WebhookDelivered, DeliveredAt: new(testNow), ResponseStatusCode: new(200)}},
		{"one before the last retries", testMaxAttempts - 1, 500, nil, domain.WebhookAttemptResult{Status: domain.WebhookRetrying, NextRetryAt: new(testNow.Add(8 * time.Minute)), ResponseStatusCode: new(500), LastError: new("merchant answered HTTP 500")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event := newEvent(tt.attempt)
			svc, repo, sender := newTestService(event)
			sender.reply = func(string) (int, error) { return tt.status, tt.err }

			if _, err := svc.DeliverDue(t.Context(), 10, 1); err != nil {
				t.Fatalf("DeliverDue: %v", err)
			}
			want := tt.want
			want.ID, want.AttemptCount = event.ID, tt.attempt
			assertSaved(t, repo, want)
		})
	}
}

// Jeda berlipat dua setiap percobaan, lalu digeser jitter paling jauh ±20%.
func TestRetryDelay(t *testing.T) {
	tests := []struct {
		attempt int
		random  float64
		want    time.Duration
	}{
		{1, 0.5, time.Minute},
		{2, 0.5, 2 * time.Minute},
		{3, 0.5, 4 * time.Minute},
		{4, 0.5, 8 * time.Minute},
		{1, 0, 48 * time.Second},    // jitter terendah: 0,8 × 1 menit
		{1, 0.75, 66 * time.Second}, // 1,1 × 1 menit
		{4, 0, 384 * time.Second},   // 0,8 × 8 menit
	}
	for _, tt := range tests {
		svc, _, _ := newTestService()
		svc.random = func() float64 { return tt.random }
		if got := svc.retryDelay(tt.attempt); got != tt.want {
			t.Errorf("retryDelay(%d) with random %v = %s, want %s", tt.attempt, tt.random, got, tt.want)
		}
	}

	// Jitter sungguhan (rand.Float64) selalu di dalam ±20%.
	svc := NewService(&fakeWebhooks{}, &fakeSender{}, fakeSecrets{}, Config{Lease: testLease, MaxAttempts: testMaxAttempts, RetryBase: testRetryBase})
	for range 1000 {
		if got := svc.retryDelay(2); got < 96*time.Second || got > 144*time.Second {
			t.Fatalf("retryDelay(2) = %s, want 1m36s to 2m24s", got)
		}
	}
}

// Body rusak atau secret yang tidak bisa dibuka: gagal permanen tanpa mengirim apa pun.
func TestDeliverDue_FailsWithoutSending(t *testing.T) {
	tests := []struct {
		name   string
		edit   func(*domain.ClaimedWebhook)
		reason string
	}{
		{"secret cannot be decrypted", func(e *domain.ClaimedWebhook) { e.WebhookSecretEncrypted = "v1:other-key" }, "webhook secret cannot be decrypted"},
		{"data is not an object", func(e *domain.ClaimedWebhook) { e.Data = []byte(`[1]`) }, "invalid event data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event := newEvent(1)
			tt.edit(&event)
			svc, repo, sender := newTestService(event)

			if _, err := svc.DeliverDue(t.Context(), 10, 1); err != nil {
				t.Fatalf("DeliverDue: %v", err)
			}
			if len(sender.requests) != 0 {
				t.Errorf("sent %d requests, want none", len(sender.requests))
			}
			assertSaved(t, repo, domain.WebhookAttemptResult{ID: event.ID, AttemptCount: 1,
				Status: domain.WebhookFailed, LastError: new(tt.reason)})
		})
	}
}

// Hasil yang datang terlambat (lease sudah berpindah) bukan error: percobaan lain yang berlaku.
func TestDeliverDue_LeaseLostIsNotAnError(t *testing.T) {
	event := newEvent(1)
	svc, repo, _ := newTestService(event)
	repo.saveErr = map[uuid.UUID]error{event.ID: domain.ErrWebhookLeaseLost}

	if n, err := svc.DeliverDue(t.Context(), 10, 1); err != nil || n != 1 {
		t.Errorf("DeliverDue = %d, %v; want 1, nil", n, err)
	}
}

// Penyimpanan yang gagal dilaporkan, tanpa menghentikan event lain di putaran yang sama.
func TestDeliverDue_ReportsSaveErrors(t *testing.T) {
	broken, fine := newEvent(1), newEvent(1)
	svc, repo, _ := newTestService(broken, fine)
	repo.saveErr = map[uuid.UUID]error{broken.ID: errors.New("database down")}

	n, err := svc.DeliverDue(t.Context(), 10, 1)
	if n != 2 || err == nil || !strings.Contains(err.Error(), broken.ID.String()) {
		t.Fatalf("DeliverDue = %d, %v; want 2 and an error naming %s", n, err, broken.ID)
	}
	if len(repo.saved) != 1 || repo.saved[0].ID != fine.ID {
		t.Errorf("saved %+v, want only %s", repo.saved, fine.ID)
	}
}

func TestDeliverDue_ClaimError(t *testing.T) {
	svc, repo, sender := newTestService()
	repo.claimErr = errors.New("database down")

	if n, err := svc.DeliverDue(t.Context(), 10, 1); n != 0 || !errors.Is(err, repo.claimErr) {
		t.Errorf("DeliverDue = %d, %v; want 0 and the claim error", n, err)
	}
	if len(sender.requests) != 0 {
		t.Errorf("sent %d requests, want none", len(sender.requests))
	}
}

func TestDeliverDue_InvalidArguments(t *testing.T) {
	svc, repo, _ := newTestService(newEvent(1))
	for _, args := range [][2]int{{0, 1}, {10, 0}, {-1, -1}} {
		if _, err := svc.DeliverDue(t.Context(), args[0], args[1]); err == nil {
			t.Errorf("DeliverDue(%d, %d) err = nil, want an error", args[0], args[1])
		}
	}
	if len(repo.claims) != 0 {
		t.Errorf("claimed %d times, want none", len(repo.claims))
	}
}

// Lima event dengan concurrency 2: dua dikirim bersamaan, sisanya menunggu slot kosong.
func TestDeliverDue_LimitsConcurrency(t *testing.T) {
	events := []domain.ClaimedWebhook{newEvent(1), newEvent(1), newEvent(1), newEvent(1), newEvent(1)}
	svc, repo, sender := newTestService(events...)
	release := make(chan struct{})
	sender.block = release

	done := make(chan error)
	go func() {
		_, err := svc.DeliverDue(t.Context(), 10, 2)
		done <- err
	}()
	// Tunggu sampai dua pengiriman berjalan, lalu pastikan yang ketiga belum dimulai.
	deadline := time.Now().Add(2 * time.Second)
	for sender.inFlightNow() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("two sends never ran at the same time")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	if got := sender.started(); got != 2 {
		t.Errorf("started %d sends while 2 were in flight, want 2", got)
	}
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("DeliverDue: %v", err)
	}
	if sender.maxInFlight != 2 || len(repo.saved) != 5 {
		t.Errorf("max in flight %d, saved %d; want 2 and 5", sender.maxInFlight, len(repo.saved))
	}
}

// Server dimatikan saat merchant belum menjawab: hasil tetap disimpan dengan ctx yang tidak batal.
func TestDeliverDue_SavesAfterShutdown(t *testing.T) {
	event := newEvent(1)
	svc, repo, sender := newTestService(event)
	ctx, cancel := context.WithCancel(t.Context())
	sender.reply = func(string) (int, error) {
		cancel()
		return 0, fmt.Errorf("send webhook to toko.example: %w", context.Canceled)
	}

	if _, err := svc.DeliverDue(ctx, 10, 1); err != nil {
		t.Fatalf("DeliverDue: %v", err)
	}
	if len(repo.saved) != 1 || repo.saved[0].Status != domain.WebhookRetrying {
		t.Fatalf("saved %+v, want one retrying result", repo.saved)
	}
	if repo.saveCtxErr != nil {
		t.Errorf("save ctx err = %v, want a live ctx", repo.saveCtxErr)
	}
}

func TestTruncate(t *testing.T) {
	long := strings.Repeat("é", maxLastError+10)
	got := truncate(long)
	if utf8.RuneCountInString(got) != maxLastError || !utf8.ValidString(got) {
		t.Errorf("truncate = %d runes, valid %v; want %d valid runes", utf8.RuneCountInString(got), utf8.ValidString(got), maxLastError)
	}
	if short := "merchant answered HTTP 500"; truncate(short) != short {
		t.Errorf("truncate(%q) changed a short message", short)
	}
}

func TestNewService_PanicsOnInvalidConfig(t *testing.T) {
	valid := Config{Lease: testLease, MaxAttempts: testMaxAttempts, RetryBase: testRetryBase}
	noLease, noAttempts, noBase := valid, valid, valid
	noLease.Lease, noAttempts.MaxAttempts, noBase.RetryBase = 0, 0, 0
	for _, cfg := range []Config{noLease, noAttempts, noBase} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("NewService(%+v) did not panic", cfg)
				}
			}()
			NewService(&fakeWebhooks{}, &fakeSender{}, fakeSecrets{}, cfg)
		}()
	}
}

// newEvent membuat event payment.succeeded yang sedang diklaim pada percobaan ke-attempt.
func newEvent(attempt int) domain.ClaimedWebhook {
	return domain.ClaimedWebhook{
		ID:                     uuid.New(),
		MerchantID:             uuid.New(),
		PaymentRequestID:       uuid.New(),
		Type:                   domain.WebhookPaymentSucceeded,
		Data:                   []byte(`{"amount": "10000.00", "status": "paid"}`),
		TargetURL:              "https://toko.example/webhook",
		AttemptCount:           attempt,
		CreatedAt:              testNow.Add(-time.Second),
		WebhookSecretEncrypted: "v1:toko",
	}
}

func newTestService(events ...domain.ClaimedWebhook) (*Service, *fakeWebhooks, *fakeSender) {
	repo := &fakeWebhooks{claim: events}
	sender := &fakeSender{}
	svc := NewService(repo, sender, fakeSecrets{"v1:toko": testSecret},
		Config{Lease: testLease, MaxAttempts: testMaxAttempts, RetryBase: testRetryBase})
	svc.now = func() time.Time { return testNow }
	svc.random = func() float64 { return 0.5 } // jitter netral: jeda tepat RetryBase·2^(n-1)
	return svc, repo, sender
}

func assertSaved(t *testing.T, repo *fakeWebhooks, want domain.WebhookAttemptResult) {
	t.Helper()
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d results, want 1", len(repo.saved))
	}
	got := repo.saved[0]
	if fmt.Sprint(flat(got)) != fmt.Sprint(flat(want)) {
		t.Errorf("saved\n%v\nwant\n%v", flat(got), flat(want))
	}
}

// flat menampilkan isi pointer, supaya hasil bisa dibandingkan dan dibaca saat test gagal.
func flat(r domain.WebhookAttemptResult) string {
	show := func(v any) string {
		switch p := v.(type) {
		case *time.Time:
			if p != nil {
				return p.Format(time.RFC3339)
			}
		case *int:
			if p != nil {
				return fmt.Sprint(*p)
			}
		case *string:
			if p != nil {
				return *p
			}
		}
		return "nil"
	}
	return fmt.Sprintf("id=%s attempt=%d status=%s next=%s delivered=%s code=%s error=%s",
		r.ID, r.AttemptCount, r.Status, show(r.NextRetryAt), show(r.DeliveredAt), show(r.ResponseStatusCode), show(r.LastError))
}

type claimCall struct {
	now, leaseUntil time.Time
	limit           int
}

// fakeWebhooks mengembalikan event yang sudah ditentukan dan mencatat hasil yang disimpan.
type fakeWebhooks struct {
	mu         sync.Mutex
	claim      []domain.ClaimedWebhook
	claimErr   error
	claims     []claimCall
	saved      []domain.WebhookAttemptResult
	saveErr    map[uuid.UUID]error
	saveCtxErr error
}

func (f *fakeWebhooks) ClaimDueWebhooks(_ context.Context, now, leaseUntil time.Time, limit int) ([]domain.ClaimedWebhook, error) {
	f.claims = append(f.claims, claimCall{now, leaseUntil, limit})
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	return f.claim, nil
}

func (f *fakeWebhooks) SaveWebhookResult(ctx context.Context, r domain.WebhookAttemptResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		f.saveCtxErr = ctx.Err()
	}
	if err := f.saveErr[r.ID]; err != nil {
		return err
	}
	f.saved = append(f.saved, r)
	return nil
}

type sentRequest struct {
	url    string
	header http.Header
	body   []byte
}

// fakeSender mencatat setiap pengiriman. reply menentukan jawaban merchant (bawaan 200), dan
// block, bila diisi, menahan setiap pengiriman sampai channel itu ditutup.
type fakeSender struct {
	mu          sync.Mutex
	reply       func(url string) (int, error)
	block       chan struct{}
	requests    []sentRequest
	inFlight    int
	maxInFlight int
}

func (f *fakeSender) Send(_ context.Context, rawURL string, header http.Header, body []byte) (int, error) {
	f.mu.Lock()
	f.requests = append(f.requests, sentRequest{rawURL, header.Clone(), body})
	f.inFlight++
	f.maxInFlight = max(f.maxInFlight, f.inFlight)
	f.mu.Unlock()
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	f.inFlight--
	f.mu.Unlock()
	if f.reply == nil {
		return 200, nil
	}
	return f.reply(rawURL)
}

func (f *fakeSender) inFlightNow() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inFlight
}

func (f *fakeSender) started() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeSender) only(t *testing.T) sentRequest {
	t.Helper()
	if len(f.requests) != 1 {
		t.Fatalf("sent %d requests, want 1", len(f.requests))
	}
	return f.requests[0]
}

// fakeSecrets memetakan secret terenkripsi ke aslinya; yang tidak dikenal gagal dibuka.
type fakeSecrets map[string]string

func (f fakeSecrets) DecryptWebhookSecret(encrypted string) (string, error) {
	secret, ok := f[encrypted]
	if !ok {
		return "", errors.New("credential: invalid encrypted secret")
	}
	return secret, nil
}
