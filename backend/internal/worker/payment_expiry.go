package worker

import (
	"context"
	"time"

	"go.uber.org/zap"
)

// maxPaymentExpiryTimeout membatasi satu putaran scanner walau intervalnya panjang.
const maxPaymentExpiryTimeout = 30 * time.Second

// PaymentExpirer adalah usecase yang dibutuhkan scanner auto-expire (dipenuhi *payment.Service).
type PaymentExpirer interface {
	ExpireDue(ctx context.Context, batchSize int) (int, error)
}

// PaymentExpiry membuat job scanner auto-expire invoice (T2.3). Checkout tidak bergantung padanya
// (PaymentRequest.IsExpired memeriksa expires_at sendiri); scanner merapikan status supaya daftar
// invoice merchant dan admin benar.
func PaymentExpiry(svc PaymentExpirer, log *zap.Logger, interval time.Duration, batchSize int) Job {
	return Job{
		Name:     "payment-expiry",
		Interval: interval,
		Timeout:  min(interval, maxPaymentExpiryTimeout),
		Run: func(ctx context.Context) error {
			n, err := svc.ExpireDue(ctx, batchSize)
			// Dicatat juga saat error: batch yang sudah selesai memang sudah expired di database.
			if n > 0 {
				log.Info("payment requests expired", zap.String("job", "payment-expiry"), zap.Int("count", n))
			}
			return err
		},
	}
}
