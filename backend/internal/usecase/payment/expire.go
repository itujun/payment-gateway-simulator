package payment

import (
	"context"
	"fmt"
)

// ExpireDue menjalankan satu putaran scanner auto-expire: invoice pending yang batas bayarnya
// sudah lewat ditandai expired, batch demi batch sampai batch terakhir tidak penuh. Seluruh
// putaran memakai satu titik waktu, jadi jumlah invoice yang bisa ditandai terbatas dan putaran
// pasti selesai; invoice yang lewat batas di tengah putaran menunggu putaran berikutnya.
// Mengembalikan jumlah invoice yang ditandai, termasuk batch yang sudah selesai sebelum error.
func (s *Service) ExpireDue(ctx context.Context, batchSize int) (int, error) {
	if batchSize < 1 {
		return 0, fmt.Errorf("payment: expire due: invalid batch size %d", batchSize)
	}
	now := s.now()
	total := 0
	for {
		n, err := s.payments.ExpireDuePaymentRequests(ctx, now, batchSize)
		total += n
		if err != nil {
			return total, fmt.Errorf("payment: expire due: %w", err)
		}
		if n < batchSize {
			return total, nil
		}
	}
}
