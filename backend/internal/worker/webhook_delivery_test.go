package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type fakeDeliverer struct {
	n     int
	err   error
	calls [][2]int
}

func (f *fakeDeliverer) DeliverDue(_ context.Context, batchSize, concurrency int) (int, error) {
	f.calls = append(f.calls, [2]int{batchSize, concurrency})
	return f.n, f.err
}

func TestWebhookDelivery(t *testing.T) {
	tests := []struct {
		name     string
		n        int
		err      error
		wantWake bool
		wantLog  bool
	}{
		{name: "nothing due", n: 0},
		{name: "partial batch", n: 2, wantLog: true},
		// Batch penuh: mungkin masih ada event jatuh tempo, jadi putaran berikutnya langsung.
		{name: "full batch", n: 3, wantWake: true, wantLog: true},
		{name: "database error", err: errors.New("database down")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeDeliverer{n: tt.n, err: tt.err}
			core, logs := observer.New(zap.InfoLevel)
			wake := NewSignal()
			job := WebhookDelivery(svc, zap.New(core), 5*time.Second, 10*time.Second, 3, wake)

			err := job.Run(t.Context())
			if !errors.Is(err, tt.err) {
				t.Errorf("Run err = %v, want %v", err, tt.err)
			}
			if len(svc.calls) != 1 || svc.calls[0] != [2]int{3, 3} {
				t.Errorf("DeliverDue calls = %v, want one call with batch 3, concurrency 3", svc.calls)
			}
			select {
			case <-wake.wakeChan():
				if !tt.wantWake {
					t.Error("job woke itself up, want it to wait for the interval")
				}
			default:
				if tt.wantWake {
					t.Error("job did not wake itself up after a full batch")
				}
			}
			wantLogs := 0
			if tt.wantLog {
				wantLogs = 1
			}
			if got := logs.FilterMessage("webhooks attempted").Len(); got != wantLogs {
				t.Errorf("logged %d count lines, want %d", got, wantLogs)
			}
		})
	}
}

// Satu putaran = satu gelombang pengiriman: batas waktunya satu percobaan ditambah klaim.
func TestWebhookDelivery_Settings(t *testing.T) {
	job := WebhookDelivery(&fakeDeliverer{}, zap.NewNop(), 5*time.Second, 10*time.Second, 3, nil)
	if job.Name != "webhook-delivery" || job.Interval != 5*time.Second || job.Timeout != 15*time.Second {
		t.Errorf("job = %s every %s, timeout %s; want webhook-delivery every 5s, timeout 15s", job.Name, job.Interval, job.Timeout)
	}
	// Tanpa Signal, batch penuh tidak panic.
	full := WebhookDelivery(&fakeDeliverer{n: 3}, zap.NewNop(), time.Second, time.Second, 3, nil)
	if err := full.Run(t.Context()); err != nil {
		t.Errorf("Run: %v", err)
	}
}
