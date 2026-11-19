//go:build integration

package idempotency_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testredis"
	goredis "github.com/redis/go-redis/v9"
)

const (
	hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// newKey membuat Key dengan subjek acak, supaya test yang berbagi satu Redis tidak bertabrakan.
func newKey() idempotency.Key {
	return idempotency.Key{Subject: uuid.NewString(), Endpoint: "wallet-transfer", Value: "key-1"}
}

// redisKey ditulis literal, bukan memanggil kode yang diuji, supaya format key di Redis terkunci.
func redisKey(k idempotency.Key) string {
	return "idempotency:" + k.Subject + ":" + k.Endpoint + ":" + k.Value
}

func begin(t *testing.T, store *idempotency.Store, key idempotency.Key, hash string) idempotency.Outcome {
	t.Helper()
	outcome, err := store.Begin(context.Background(), key, hash)
	if err != nil {
		t.Fatalf("Begin() error = %v", err)
	}
	return outcome
}

func TestStore_Begin(t *testing.T) {
	client := testredis.Client(t)
	store := idempotency.NewStore(client)
	ctx := context.Background()
	key := newKey()

	first := begin(t, store, key, hashA)
	if first.State != idempotency.StateStarted || first.Lease == "" {
		t.Fatalf("first Begin = %+v, want started with lease", first)
	}

	ttl, err := client.PTTL(ctx, redisKey(key)).Result()
	if err != nil {
		t.Fatalf("PTTL: %v", err)
	}
	if ttl <= 0 || ttl > idempotency.ProcessingTTL {
		t.Errorf("processing TTL = %s, want (0, %s]", ttl, idempotency.ProcessingTTL)
	}

	if got := begin(t, store, key, hashA); got.State != idempotency.StateInProgress || got.Lease != "" {
		t.Errorf("same request while processing = %+v, want in progress without lease", got)
	}
	if got := begin(t, store, key, hashB); got.State != idempotency.StateMismatch {
		t.Errorf("other request while processing = %+v, want mismatch", got)
	}

	// Subjek lain dengan key yang sama tidak terpengaruh.
	other := key
	other.Subject = uuid.NewString()
	if got := begin(t, store, other, hashB); got.State != idempotency.StateStarted {
		t.Errorf("other subject = %+v, want started", got)
	}
}

func TestStore_CompleteReplays(t *testing.T) {
	client := testredis.Client(t)
	store := idempotency.NewStore(client)
	ctx := context.Background()
	key := newKey()

	started := begin(t, store, key, hashA)
	// Body memuat byte nol dan bukan UTF-8, untuk membuktikan Redis menyimpannya utuh.
	want := idempotency.Response{Status: 201, ContentType: "application/json; charset=utf-8", Body: []byte("{\"id\":1}\x00\xff")}
	if err := store.Complete(ctx, key, started.Lease, want); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}

	got := begin(t, store, key, hashA)
	if got.State != idempotency.StateCompleted {
		t.Fatalf("Begin after Complete = %+v, want completed", got)
	}
	if got.Response.Status != want.Status || got.Response.ContentType != want.ContentType || !bytes.Equal(got.Response.Body, want.Body) {
		t.Errorf("replayed response = %+v, want %+v", got.Response, want)
	}
	if got := begin(t, store, key, hashB); got.State != idempotency.StateMismatch {
		t.Errorf("other request after Complete = %+v, want mismatch", got)
	}

	ttl, err := client.PTTL(ctx, redisKey(key)).Result()
	if err != nil {
		t.Fatalf("PTTL: %v", err)
	}
	if ttl <= idempotency.ProcessingTTL || ttl > idempotency.CompletedTTL {
		t.Errorf("completed TTL = %s, want (%s, %s]", ttl, idempotency.ProcessingTTL, idempotency.CompletedTTL)
	}
	if lease, err := client.HExists(ctx, redisKey(key), "lease").Result(); err != nil || lease {
		t.Errorf("lease field still stored after Complete (exists=%v, err=%v)", lease, err)
	}
}

func TestStore_ReleaseAllowsRetry(t *testing.T) {
	store := idempotency.NewStore(testredis.Client(t))
	ctx := context.Background()
	key := newKey()

	started := begin(t, store, key, hashA)
	if err := store.Release(ctx, key, started.Lease); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	// Setelah dilepas, request dengan isi lain pun boleh memakai key ini.
	if got := begin(t, store, key, hashB); got.State != idempotency.StateStarted {
		t.Errorf("Begin after Release = %+v, want started", got)
	}
}

func TestStore_OnlyLeaseOwnerCanFinish(t *testing.T) {
	client := testredis.Client(t)
	store := idempotency.NewStore(client)
	ctx := context.Background()
	response := idempotency.Response{Status: 200, ContentType: "application/json", Body: []byte(`{}`)}

	t.Run("wrong lease", func(t *testing.T) {
		key := newKey()
		begin(t, store, key, hashA)

		if err := store.Complete(ctx, key, "not-the-lease", response); !errors.Is(err, idempotency.ErrLeaseLost) {
			t.Errorf("Complete() error = %v, want ErrLeaseLost", err)
		}
		if err := store.Release(ctx, key, "not-the-lease"); !errors.Is(err, idempotency.ErrLeaseLost) {
			t.Errorf("Release() error = %v, want ErrLeaseLost", err)
		}
		if got := begin(t, store, key, hashA); got.State != idempotency.StateInProgress {
			t.Errorf("record after foreign Complete/Release = %+v, want still in progress", got)
		}
	})

	t.Run("expired and taken by another request", func(t *testing.T) {
		key := newKey()
		slow := begin(t, store, key, hashA)
		// Meniru ProcessingTTL yang habis saat request lambat masih berjalan.
		if err := client.Del(ctx, redisKey(key)).Err(); err != nil {
			t.Fatalf("Del: %v", err)
		}
		retry := begin(t, store, key, hashA)
		if retry.State != idempotency.StateStarted {
			t.Fatalf("retry = %+v, want started", retry)
		}

		if err := store.Release(ctx, key, slow.Lease); !errors.Is(err, idempotency.ErrLeaseLost) {
			t.Errorf("Release() by expired owner error = %v, want ErrLeaseLost", err)
		}
		if err := store.Complete(ctx, key, slow.Lease, response); !errors.Is(err, idempotency.ErrLeaseLost) {
			t.Errorf("Complete() by expired owner error = %v, want ErrLeaseLost", err)
		}
		if err := store.Complete(ctx, key, retry.Lease, response); err != nil {
			t.Errorf("Complete() by current owner error = %v", err)
		}
	})

	t.Run("after complete", func(t *testing.T) {
		key := newKey()
		started := begin(t, store, key, hashA)
		if err := store.Complete(ctx, key, started.Lease, response); err != nil {
			t.Fatalf("Complete() error = %v", err)
		}
		// Hasil yang sudah tersimpan tidak boleh terhapus atau tertimpa, walau oleh pemiliknya.
		if err := store.Release(ctx, key, started.Lease); !errors.Is(err, idempotency.ErrLeaseLost) {
			t.Errorf("Release() after Complete error = %v, want ErrLeaseLost", err)
		}
		if err := store.Complete(ctx, key, started.Lease, idempotency.Response{Status: 500}); !errors.Is(err, idempotency.ErrLeaseLost) {
			t.Errorf("second Complete() error = %v, want ErrLeaseLost", err)
		}
		if got := begin(t, store, key, hashA); got.Response.Status != 200 {
			t.Errorf("replayed status = %d, want 200", got.Response.Status)
		}
	})
}

func TestStore_ConcurrentBeginOnlyOneStarts(t *testing.T) {
	client := testredis.Client(t)
	store := idempotency.NewStore(client)
	key := newKey()
	const n = 10

	// Pool dipanaskan dulu: tanpa itu goroutine pertama bisa selesai sebelum yang lain
	// terhubung, sehingga semuanya berjalan berurutan dan balapan tidak pernah terjadi.
	warm := make([]*goredis.Conn, n)
	for i := range warm {
		warm[i] = client.Conn()
		if err := warm[i].Ping(context.Background()).Err(); err != nil {
			t.Fatalf("warm pool: %v", err)
		}
	}
	for _, conn := range warm {
		if err := conn.Close(); err != nil {
			t.Fatalf("return warm conn: %v", err)
		}
	}

	start := make(chan struct{})
	states := make([]idempotency.State, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			outcome, err := store.Begin(context.Background(), key, hashA)
			states[i], errs[i] = outcome.State, err
		})
	}
	close(start)
	wg.Wait()

	counts := map[idempotency.State]int{}
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("Begin() #%d error = %v", i, errs[i])
		}
		counts[states[i]]++
	}
	if counts[idempotency.StateStarted] != 1 || counts[idempotency.StateInProgress] != n-1 {
		t.Errorf("states = %v, want 1 started and %d in progress", counts, n-1)
	}
}

func TestStore_RedisDown(t *testing.T) {
	// Client ke port tertutup: semua operasi harus mengembalikan error, bukan hasil palsu.
	client := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", DialTimeout: 200 * time.Millisecond, MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	store := idempotency.NewStore(client)
	ctx := context.Background()
	key := newKey()

	if _, err := store.Begin(ctx, key, hashA); err == nil {
		t.Error("Begin() error = nil, want error")
	}
	if err := store.Complete(ctx, key, "lease", idempotency.Response{Status: 200}); err == nil || errors.Is(err, idempotency.ErrLeaseLost) {
		t.Errorf("Complete() error = %v, want connection error", err)
	}
	if err := store.Release(ctx, key, "lease"); err == nil || errors.Is(err, idempotency.ErrLeaseLost) {
		t.Errorf("Release() error = %v, want connection error", err)
	}
}
