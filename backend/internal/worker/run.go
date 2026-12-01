package worker

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"
)

// Job adalah pekerjaan yang dijalankan Run secara berkala.
type Job struct {
	// Name muncul di setiap log job ini.
	Name string
	// Interval adalah jarak antar putaran.
	Interval time.Duration
	// Timeout membatasi satu putaran, supaya query yang menggantung tidak menahan putaran
	// berikutnya selamanya.
	Timeout time.Duration
	// Run adalah satu putaran. Error dicatat, lalu job tetap dijalankan di putaran berikutnya:
	// gangguan database sesaat tidak mematikan worker.
	Run func(ctx context.Context) error
	// Wake opsional: bila diisi, putaran berikutnya dimulai begitu Signal ini dibunyikan, tanpa
	// menunggu Interval. Nil berarti hanya mengikuti Interval.
	Wake *Signal
}

// Signal membangunkan job dari luar (mis. setelah checkout COMMIT). Beberapa Notify sebelum job
// sempat bangun digabung menjadi satu putaran, karena satu putaran sudah mengambil semua yang
// jatuh tempo.
type Signal struct {
	ch chan struct{}
}

// NewSignal membuat Signal.
func NewSignal() *Signal {
	return &Signal{ch: make(chan struct{}, 1)}
}

// Notify membangunkan job. Tidak pernah menunggu, jadi aman dipanggil dari handler request.
// Signal nil diabaikan, supaya pemakai yang tidak memasang worker tidak perlu memeriksanya.
func (s *Signal) Notify() {
	if s == nil {
		return
	}
	select {
	case s.ch <- struct{}{}:
	default: // sudah ada bangunan yang menunggu
	}
}

// wakeChan mengembalikan channel Signal, atau nil bila Signal nil. Menerima dari channel nil
// menunggu selamanya, jadi cabang select-nya tidak pernah terpilih.
func (s *Signal) wakeChan() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.ch
}

// Run menjalankan job sekali saat start, lalu setiap Interval atau setiap job.Wake dibunyikan,
// sampai ctx selesai. Putaran tidak pernah tumpang tindih: putaran yang lebih lama dari Interval
// menunda putaran berikutnya (time.Ticker membuang tick yang terlewat). Run baru kembali setelah putaran yang sedang
// berjalan selesai, jadi pemanggil bisa menunggunya sebelum menutup pool database.
// Job yang tidak lengkap membuat panic saat dirakit (fail fast), seperti RequireRole.
func Run(ctx context.Context, log *zap.Logger, job Job) {
	if job.Name == "" || job.Interval <= 0 || job.Timeout <= 0 || job.Run == nil {
		panic("worker: job " + job.Name + " needs a name, a positive interval and timeout, and a run function")
	}
	log = log.With(zap.String("job", job.Name))
	log.Info("worker started", zap.Duration("interval", job.Interval))
	defer log.Info("worker stopped")

	ticker := time.NewTicker(job.Interval)
	defer ticker.Stop()
	for {
		runOnce(ctx, log, job)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-job.Wake.wakeChan():
		}
	}
}

// runOnce menjalankan satu putaran dengan batas waktu job.Timeout.
func runOnce(ctx context.Context, log *zap.Logger, job Job) {
	if ctx.Err() != nil {
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, job.Timeout)
	defer cancel()

	err := job.Run(runCtx)
	switch {
	case err == nil:
	case ctx.Err() != nil && errors.Is(err, context.Canceled):
		// Shutdown di tengah putaran adalah hal normal, bukan gangguan.
	default:
		log.Error("worker run failed", zap.Error(err))
	}
}
