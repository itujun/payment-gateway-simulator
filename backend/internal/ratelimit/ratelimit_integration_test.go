//go:build integration

package ratelimit

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testredis"
	goredis "github.com/redis/go-redis/v9"
)

// Test di file ini menjalankan Limiter ke Redis asli. Yang dibuktikan: jatah penuh boleh dipakai
// sekaligus lalu terisi satu per Period/Limit, hitungan dipisah per rule dan per subjek tetapi
// dipakai bersama oleh semua instance API, key Redis hilang sendiri, dan Redis mati menjadi error
// (keputusan fail open ada di middleware, bukan di sini). Ini pengaman sebelum redis_rate di-upgrade.

func TestMain(m *testing.M) {
	os.Exit(testredis.Run(m))
}

// newRule membuat rule bernama unik, karena satu container Redis dipakai bersama semua test.
func newRule(limit int, period time.Duration) Rule {
	return Rule{Name: "test-" + strings.ReplaceAll(uuid.NewString(), "-", ""), Limit: limit, Period: period}
}

// allow memanggil Allow dan menghentikan test bila Redis gagal.
func allow(t *testing.T, l *Limiter, rule Rule, subject string) Result {
	t.Helper()
	got, err := l.Allow(t.Context(), rule, subject)
	if err != nil {
		t.Fatalf("Allow(%s, %s): %v", rule.Name, subject, err)
	}
	return got
}

// Tiga request per 3 detik: ketiganya boleh beruntun, yang keempat ditolak dan harus menunggu
// satu tiket terisi (3 detik / 3 = 1 detik).
func TestLimiter_BurstThenRejects(t *testing.T) {
	limiter := NewLimiter(testredis.Client(t))
	rule := newRule(3, 3*time.Second)

	for i := 1; i <= 3; i++ {
		if got := allow(t, limiter, rule, "budi"); !got.Allowed {
			t.Fatalf("request %d = %+v, want allowed within the burst", i, got)
		}
	}
	got := allow(t, limiter, rule, "budi")
	if got.Allowed {
		t.Fatal("request 4 allowed, want rejected after the burst")
	}
	// Tiket berikutnya terisi 1 detik setelah request pertama; tiga request beruntun hanya memakan
	// beberapa milidetik, jadi sisa tunggunya hampir 1 detik. Batas bawah ini menangkap kecepatan isi
	// ulang yang salah (mis. dua kali lebih cepat → ±500 ms).
	if got.RetryAfter < 900*time.Millisecond || got.RetryAfter > time.Second {
		t.Errorf("RetryAfter = %s, want between 900ms and 1s (one ticket per Period/Limit)", got.RetryAfter)
	}
}

// Setelah RetryAfter lewat, tepat satu tiket terisi: satu request lolos, berikutnya ditolak lagi.
func TestLimiter_RefillsOneTicketAtATime(t *testing.T) {
	limiter := NewLimiter(testredis.Client(t))
	// Satu tiket per 500 ms: cukup lebar supaya runner CI yang lambat tetap sempat mengirim request
	// kedua sebelum tiket berikutnya terisi.
	rule := newRule(3, 1500*time.Millisecond)

	for range 3 {
		allow(t, limiter, rule, "budi")
	}
	rejected := allow(t, limiter, rule, "budi")
	if rejected.Allowed {
		t.Fatal("request after the burst allowed, want rejected")
	}

	time.Sleep(rejected.RetryAfter + 50*time.Millisecond)
	if got := allow(t, limiter, rule, "budi"); !got.Allowed {
		t.Errorf("request after RetryAfter = %+v, want allowed", got)
	}
	if got := allow(t, limiter, rule, "budi"); got.Allowed {
		t.Error("second request after one refill allowed, want only one ticket refilled")
	}
}

// Jatah dihitung per (rule, subjek): Budi yang kehabisan tidak menghabiskan jatah Sari, dan rule
// lain untuk Budi tetap utuh. Dua Limiter di atas Redis yang sama (dua instance API) berbagi hitungan.
func TestLimiter_CountsPerRuleAndSubject(t *testing.T) {
	client := testredis.Client(t)
	first, second := NewLimiter(client), NewLimiter(client)
	rule := newRule(2, time.Minute)

	allow(t, first, rule, "budi")
	allow(t, second, rule, "budi") // instance lain, jatah yang sama
	if got := allow(t, first, rule, "budi"); got.Allowed {
		t.Error("third request for budi across two instances allowed, want the shared limit of 2")
	}

	if got := allow(t, first, rule, "sari"); !got.Allowed {
		t.Error("sari rejected, want her own limit")
	}
	if got := allow(t, first, newRule(2, time.Minute), "budi"); !got.Allowed {
		t.Error("budi rejected by another rule, want a separate count per rule")
	}
}

// Key Redis berbentuk rate:<rule>:<subjek> (dibaca test middleware dan saat debugging di
// redis-cli) dan punya TTL, jadi subjek yang berhenti datang tidak menumpuk di Redis.
func TestLimiter_KeyExpires(t *testing.T) {
	client := testredis.Client(t)
	rule := newRule(5, 10*time.Second)

	allow(t, NewLimiter(client), rule, "budi")

	key := "rate:" + rule.Name + ":budi"
	ttl, err := client.PTTL(t.Context(), key).Result()
	if err != nil {
		t.Fatalf("PTTL %s: %v", key, err)
	}
	// Satu tiket terpakai terisi lagi dalam Period/Limit = 2 detik; setelah itu key tidak berguna.
	if ttl <= 0 || ttl > 2*time.Second {
		t.Errorf("TTL of %s = %s, want more than 0 and at most 2s", key, ttl)
	}
}

// Redis mati: Allow mengembalikan error yang menyebut rule-nya, bukan keputusan palsu. Middleware
// RateLimit yang memutuskan fail open.
func TestLimiter_RedisDown(t *testing.T) {
	client := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", DialTimeout: 200 * time.Millisecond, MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	rule := newRule(5, time.Minute)

	got, err := NewLimiter(client).Allow(t.Context(), rule, "budi")
	if err == nil || !strings.Contains(err.Error(), rule.Name) {
		t.Errorf("Allow() error = %v, want a connection error naming %s", err, rule.Name)
	}
	if got != (Result{}) {
		t.Errorf("Allow() result = %+v, want zero value", got)
	}
}
