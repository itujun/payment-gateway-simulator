package payment

import (
	"errors"
	"testing"
	"time"
)

// newExpireService membuat Service dengan fake repository berisi hasil per batch. Jamnya maju
// satu detik setiap dibaca, jadi pembacaan jam per batch terlihat sebagai now yang berbeda;
// now yang dikembalikan adalah pembacaan pertama.
func newExpireService(results []int, err error) (*Service, *fakePayments, time.Time) {
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	payments := &fakePayments{expireResults: results, expireErr: err}
	svc := NewService(&fakeMerchants{}, payments, Config{})
	next := start
	svc.now = func() time.Time {
		now := next
		next = next.Add(time.Second)
		return now
	}
	return svc, payments, start
}

// Batch diulang selama batch sebelumnya penuh, dengan satu titik waktu dan ukuran batch yang sama.
func TestExpireDue_RepeatsWhileBatchIsFull(t *testing.T) {
	tests := []struct {
		name    string
		results []int
		total   int
	}{
		{"nothing due", []int{0}, 0},
		{"one partial batch", []int{2}, 2},
		{"full batches then partial", []int{3, 3, 1}, 7},
		// Batch penuh terakhir belum tentu yang terakhir: satu query lagi baru tahu sudah habis.
		{"exact multiple", []int{3, 3, 0}, 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, payments, now := newExpireService(tt.results, nil)

			total, err := svc.ExpireDue(t.Context(), 3)
			if err != nil {
				t.Fatalf("ExpireDue: %v", err)
			}
			if total != tt.total {
				t.Errorf("total = %d, want %d", total, tt.total)
			}
			if len(payments.expireCalls) != len(tt.results) {
				t.Fatalf("batches = %d, want %d", len(payments.expireCalls), len(tt.results))
			}
			for i, call := range payments.expireCalls {
				if !call.now.Equal(now) || call.limit != 3 {
					t.Errorf("batch %d = (%v, %d), want (%v, 3)", i, call.now, call.limit, now)
				}
			}
		})
	}
}

// Error di tengah putaran menghentikan putaran, tetapi jumlah batch yang sudah selesai tetap
// dilaporkan (invoice itu memang sudah expired di database).
func TestExpireDue_StopsOnError(t *testing.T) {
	dbErr := errors.New("connection reset")
	svc, payments, _ := newExpireService([]int{3, 0}, dbErr)

	total, err := svc.ExpireDue(t.Context(), 3)
	if !errors.Is(err, dbErr) {
		t.Errorf("err = %v, want %v", err, dbErr)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(payments.expireCalls) != 2 {
		t.Errorf("batches = %d, want 2", len(payments.expireCalls))
	}
}

// Ukuran batch tidak sah adalah bug pemanggil: ditolak tanpa menyentuh database.
func TestExpireDue_RejectsInvalidBatchSize(t *testing.T) {
	for _, size := range []int{0, -1} {
		svc, payments, _ := newExpireService(nil, nil)

		if _, err := svc.ExpireDue(t.Context(), size); err == nil {
			t.Errorf("batch size %d: err = nil, want an error", size)
		}
		if len(payments.expireCalls) != 0 {
			t.Errorf("batch size %d: repository called %d times, want 0", size, len(payments.expireCalls))
		}
	}
}
