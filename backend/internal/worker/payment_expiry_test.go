package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

type fakeExpirer struct {
	n         int
	err       error
	batchSize int
}

func (f *fakeExpirer) ExpireDue(_ context.Context, batchSize int) (int, error) {
	f.batchSize = batchSize
	return f.n, f.err
}

func TestPaymentExpiry(t *testing.T) {
	dbErr := errors.New("connection reset")
	tests := []struct {
		name    string
		n       int
		err     error
		wantLog bool
	}{
		{name: "nothing due", n: 0},
		{name: "some expired", n: 3, wantLog: true},
		// Batch yang selesai sebelum error tetap dilaporkan.
		{name: "error after some batches", n: 500, err: dbErr, wantLog: true},
		{name: "error before any batch", err: dbErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			svc := &fakeExpirer{n: tt.n, err: tt.err}

			job := PaymentExpiry(svc, zap.New(core), 10*time.Second, 250)
			err := job.Run(t.Context())

			if !errors.Is(err, tt.err) {
				t.Errorf("err = %v, want %v", err, tt.err)
			}
			if svc.batchSize != 250 {
				t.Errorf("batch size = %d, want 250", svc.batchSize)
			}
			entries := logs.FilterMessage("payment requests expired").All()
			if !tt.wantLog {
				if len(entries) != 0 {
					t.Errorf("logged %d entries, want none", len(entries))
				}
				return
			}
			if len(entries) != 1 || entries[0].Level != zapcore.InfoLevel || entries[0].ContextMap()["count"] != int64(tt.n) {
				t.Errorf("logs = %v, want one info entry with count %d", entries, tt.n)
			}
		})
	}
}

// Nama, interval, dan timeout job: timeout mengikuti interval, paling lama 30 detik.
func TestPaymentExpiry_Job(t *testing.T) {
	tests := []struct {
		interval    time.Duration
		wantTimeout time.Duration
	}{
		{interval: 5 * time.Second, wantTimeout: 5 * time.Second},
		{interval: time.Minute, wantTimeout: 30 * time.Second},
	}
	for _, tt := range tests {
		job := PaymentExpiry(&fakeExpirer{}, zap.NewNop(), tt.interval, 1)
		if job.Name != "payment-expiry" || job.Interval != tt.interval || job.Timeout != tt.wantTimeout {
			t.Errorf("job = %q %v %v, want payment-expiry %v %v", job.Name, job.Interval, job.Timeout, tt.interval, tt.wantTimeout)
		}
	}
}
