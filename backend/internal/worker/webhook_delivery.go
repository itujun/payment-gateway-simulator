package worker

import (
	"context"
	"time"

	"go.uber.org/zap"
)

// claimTimeout adalah waktu untuk mengklaim satu batch event, di luar waktu pengiriman.
const claimTimeout = 5 * time.Second

// WebhookDeliverer adalah usecase yang dibutuhkan worker pengiriman (dipenuhi *webhook.Service).
type WebhookDeliverer interface {
	DeliverDue(ctx context.Context, batchSize, concurrency int) (int, error)
}

// WebhookDelivery membuat job pengiriman webhook ke merchant (T2.7). Satu putaran mengklaim
// paling banyak workers event dan mengirim semuanya bersamaan, jadi batas waktunya cukup satu
// percobaan (sendTimeout) ditambah klaim. Penyimpanan hasil punya batas waktunya sendiri di
// usecase. Batch yang penuh berarti mungkin masih ada event jatuh tempo, jadi job membangunkan
// dirinya sendiri lewat wake alih-alih menunggu interval.
func WebhookDelivery(svc WebhookDeliverer, log *zap.Logger, interval, sendTimeout time.Duration, workers int, wake *Signal) Job {
	return Job{
		Name:     "webhook-delivery",
		Interval: interval,
		Timeout:  sendTimeout + claimTimeout,
		Wake:     wake,
		Run: func(ctx context.Context) error {
			n, err := svc.DeliverDue(ctx, workers, workers)
			if n > 0 {
				log.Info("webhooks attempted", zap.String("job", "webhook-delivery"), zap.Int("count", n))
			}
			if n == workers {
				wake.Notify()
			}
			return err
		},
	}
}
