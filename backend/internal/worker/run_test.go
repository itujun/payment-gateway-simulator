package worker

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// waitTimeout adalah batas tunggu test; test yang benar selesai jauh lebih cepat.
const waitTimeout = 5 * time.Second

// startRun menjalankan Run di goroutine dan mengembalikan channel yang ditutup saat Run kembali.
func startRun(ctx context.Context, log *zap.Logger, job Job) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, log, job)
	}()
	return done
}

func waitFor[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitTimeout):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

// Putaran pertama langsung saat start (tidak menunggu satu interval), lalu berulang.
func TestRun_RunsAtStartThenEveryInterval(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rounds := make(chan struct{})
	interval := time.Hour // tanpa putaran langsung, test ini pasti timeout
	job := Job{Name: "test", Interval: interval, Timeout: time.Second, Run: func(context.Context) error {
		rounds <- struct{}{}
		return nil
	}}

	done := startRun(ctx, zap.NewNop(), job)
	waitFor(t, rounds, "the first round")
	cancel()
	waitFor(t, done, "Run to return")

	// Dengan interval pendek, putaran berikutnya datang berulang.
	ctx2, cancel2 := context.WithCancel(t.Context())
	defer cancel2()
	job.Interval = 5 * time.Millisecond
	done = startRun(ctx2, zap.NewNop(), job)
	for i := range 3 {
		waitFor(t, rounds, fmt.Sprintf("round %d", i+1))
	}
	cancel2()
	// Putaran yang sudah mulai bisa sedang menunggu channel; kuras sampai Run kembali.
	for {
		select {
		case <-rounds:
			continue
		case <-done:
			return
		case <-time.After(waitTimeout):
			t.Fatal("timed out waiting for Run to return")
		}
	}
}

// Shutdown di tengah putaran: Run menunggu putaran itu selesai sebelum kembali, jadi main.go
// bisa menutup pool database dengan aman setelah Run kembali.
func TestRun_WaitsForRunningRoundOnShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	release := make(chan struct{})
	var finished atomic.Bool
	job := Job{Name: "test", Interval: time.Hour, Timeout: time.Hour, Run: func(ctx context.Context) error {
		close(started)
		<-ctx.Done() // putaran melihat shutdown lewat ctx-nya
		<-release    // lalu masih butuh waktu untuk selesai
		finished.Store(true)
		return ctx.Err()
	}}

	done := startRun(ctx, zap.NewNop(), job)
	waitFor(t, started, "the round to start")
	cancel()
	close(release)
	waitFor(t, done, "Run to return")
	if !finished.Load() {
		t.Error("Run returned before the running round finished")
	}
}

// Error dicatat dengan nama job lalu job tetap berjalan; shutdown di tengah putaran bukan error.
func TestRun_LogsErrorsAndKeepsRunning(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	ctx, cancel := context.WithCancel(t.Context())
	rounds := make(chan int)
	var count atomic.Int32
	job := Job{Name: "flaky", Interval: 5 * time.Millisecond, Timeout: time.Second, Run: func(ctx context.Context) error {
		n := int(count.Add(1))
		if n == 1 {
			return errors.New("database unavailable")
		}
		select {
		case rounds <- n:
		case <-ctx.Done():
		}
		<-ctx.Done()
		return ctx.Err()
	}}

	done := startRun(ctx, zap.New(core), job)
	if n := waitFor(t, rounds, "the round after the error"); n != 2 {
		t.Errorf("round = %d, want 2", n)
	}
	cancel()
	waitFor(t, done, "Run to return")

	errorLogs := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(errorLogs) != 1 {
		t.Fatalf("error logs = %d, want 1 (shutdown is not an error)", len(errorLogs))
	}
	entry := errorLogs[0]
	if entry.Message != "worker run failed" || entry.ContextMap()["job"] != "flaky" ||
		entry.ContextMap()["error"] != "database unavailable" {
		t.Errorf("error log = %q %v, want worker run failed with job and error", entry.Message, entry.ContextMap())
	}
	if logs.FilterMessage("worker stopped").Len() != 1 {
		t.Error("missing worker stopped log")
	}
}

// Setiap putaran punya batas waktu sendiri, turunan ctx utama.
func TestRun_RoundHasTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	remaining := make(chan time.Duration, 1)
	job := Job{Name: "test", Interval: time.Hour, Timeout: 2 * time.Second, Run: func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			remaining <- -1
			return nil
		}
		remaining <- time.Until(deadline)
		return nil
	}}

	done := startRun(ctx, zap.NewNop(), job)
	got := waitFor(t, remaining, "the round")
	cancel()
	waitFor(t, done, "Run to return")
	if got <= 0 || got > 2*time.Second {
		t.Errorf("time until round deadline = %v, want within (0, 2s]", got)
	}
}

// Job yang tidak lengkap adalah bug penyusunan: panic saat start, bukan worker yang diam.
func TestRun_PanicsOnInvalidJob(t *testing.T) {
	valid := Job{Name: "test", Interval: time.Second, Timeout: time.Second, Run: func(context.Context) error { return nil }}
	tests := map[string]func(*Job){
		"no name":          func(j *Job) { j.Name = "" },
		"zero interval":    func(j *Job) { j.Interval = 0 },
		"negative timeout": func(j *Job) { j.Timeout = -time.Second },
		"no run function":  func(j *Job) { j.Run = nil },
	}
	for name, breakJob := range tests {
		t.Run(name, func(t *testing.T) {
			job := valid
			breakJob(&job)
			defer func() {
				if recover() == nil {
					t.Error("Run did not panic")
				}
			}()
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			Run(ctx, zap.NewNop(), job)
		})
	}
}

// Wake memulai putaran tanpa menunggu interval. Beberapa Notify selama satu putaran berjalan
// digabung menjadi satu putaran tambahan.
func TestRun_WakeStartsARoundEarly(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wake := NewSignal()
	rounds := make(chan struct{})
	release := make(chan struct{})
	job := Job{Name: "test", Interval: time.Hour, Timeout: time.Second, Wake: wake, Run: func(context.Context) error {
		rounds <- struct{}{}
		<-release
		return nil
	}}

	done := startRun(ctx, zap.NewNop(), job)
	waitFor(t, rounds, "the first round")
	wake.Notify()
	wake.Notify()
	wake.Notify()
	release <- struct{}{}
	waitFor(t, rounds, "the round started by Notify")
	release <- struct{}{}

	select {
	case <-rounds:
		t.Fatal("three Notify calls started more than one extra round")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	waitFor(t, done, "Run to return")
}

func TestSignal_NilIsIgnored(t *testing.T) {
	var s *Signal
	s.Notify() // tidak panic
	if s.wakeChan() != nil {
		t.Error("nil Signal has a wake channel")
	}
}
