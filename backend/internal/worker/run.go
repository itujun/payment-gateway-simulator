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
}

// Run menjalankan job sekali saat start, lalu setiap Interval sampai ctx selesai. Putaran tidak
// pernah tumpang tindih: putaran yang lebih lama dari Interval menunda putaran berikutnya
// (time.Ticker membuang tick yang terlewat). Run baru kembali setelah putaran yang sedang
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
