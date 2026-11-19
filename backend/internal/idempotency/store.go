package idempotency

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const (
	// ProcessingTTL lebih lama dari writeTimeout server (30 detik), jadi catatan "sedang diproses"
	// tidak hilang selama request pemiliknya masih berjalan. Bila server mati di tengah jalan,
	// catatan hilang sendiri dan client bisa mencoba lagi.
	ProcessingTTL = 60 * time.Second
	// CompletedTTL adalah berapa lama hasil disimpan untuk diputar ulang.
	CompletedTTL = 24 * time.Hour
)

// keyPrefix memisahkan key idempotency dari key lain di Redis yang sama (mis. rate limit).
const keyPrefix = "idempotency:"

// ErrLeaseLost berarti catatan "sedang diproses" milik request ini sudah tidak ada atau
// sudah dipegang request lain, biasanya karena ProcessingTTL habis lebih dulu.
var ErrLeaseLost = errors.New("idempotency lease lost")

// State adalah hasil Begin.
type State int

const (
	// StateStarted: key baru dicatat; request ini pemiliknya dan boleh diproses.
	StateStarted State = iota + 1
	// StateInProgress: request lain dengan key dan isi sama sedang diproses.
	StateInProgress
	// StateMismatch: key sudah dipakai untuk request dengan isi berbeda.
	StateMismatch
	// StateCompleted: request yang sama sudah selesai; Response berisi hasilnya.
	StateCompleted
)

// Response adalah hasil request yang disimpan untuk diputar ulang.
type Response struct {
	Status      int
	ContentType string
	Body        []byte
}

// Outcome adalah hasil Begin. Lease hanya terisi untuk StateStarted, Response hanya
// untuk StateCompleted.
type Outcome struct {
	State    State
	Lease    string
	Response Response
}

// beginScript memeriksa dan mencatat dalam satu langkah. Redis menjalankan satu skrip Lua
// tanpa diselingi perintah lain, jadi dua request dengan key sama tidak bisa sama-sama
// mendapat "started" (setara SET NX).
//
// KEYS[1] = key, ARGV[1] = request hash, ARGV[2] = lease, ARGV[3] = TTL processing (ms).
var beginScript = goredis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then
  redis.call('HSET', KEYS[1], 'status', 'processing', 'request_hash', ARGV[1], 'lease', ARGV[2])
  redis.call('PEXPIRE', KEYS[1], ARGV[3])
  return {'started'}
end
local v = redis.call('HMGET', KEYS[1], 'status', 'request_hash', 'response_code', 'content_type', 'response_body')
if v[2] ~= ARGV[1] then
  return {'mismatch'}
end
if v[1] == 'processing' then
  return {'in_progress'}
end
return {'completed', v[3], v[4], v[5]}
`)

// completeScript menyimpan hasil, hanya bila catatan masih "processing" milik lease ini.
//
// KEYS[1] = key, ARGV[1] = lease, ARGV[2] = status HTTP, ARGV[3] = content type,
// ARGV[4] = body, ARGV[5] = TTL completed (ms).
var completeScript = goredis.NewScript(`
local v = redis.call('HMGET', KEYS[1], 'status', 'lease')
if v[1] ~= 'processing' or v[2] ~= ARGV[1] then
  return 0
end
redis.call('HSET', KEYS[1], 'status', 'completed', 'response_code', ARGV[2], 'content_type', ARGV[3], 'response_body', ARGV[4])
redis.call('HDEL', KEYS[1], 'lease')
redis.call('PEXPIRE', KEYS[1], ARGV[5])
return 1
`)

// releaseScript menghapus catatan, hanya bila masih "processing" milik lease ini.
//
// KEYS[1] = key, ARGV[1] = lease.
var releaseScript = goredis.NewScript(`
local v = redis.call('HMGET', KEYS[1], 'status', 'lease')
if v[1] ~= 'processing' or v[2] ~= ARGV[1] then
  return 0
end
return redis.call('DEL', KEYS[1])
`)

// Store menyimpan catatan idempotency di Redis.
type Store struct {
	client *goredis.Client
}

// NewStore membuat Store dari client Redis yang sudah terhubung.
func NewStore(client *goredis.Client) *Store {
	return &Store{client: client}
}

// Begin mencatat bahwa request dengan key dan requestHash ini mulai diproses, atau
// melaporkan keadaan catatan yang sudah ada.
func (s *Store) Begin(ctx context.Context, key Key, requestHash string) (Outcome, error) {
	// Lease acak membuktikan kepemilikan: hanya request yang mencatat key ini yang boleh
	// menyimpan hasil atau melepasnya, walau request lain membawa isi yang sama.
	lease := rand.Text()
	reply, err := beginScript.Run(ctx, s.client, []string{redisKey(key)},
		requestHash, lease, ProcessingTTL.Milliseconds()).StringSlice()
	if err != nil {
		return Outcome{}, fmt.Errorf("idempotency begin: %w", err)
	}

	switch {
	case len(reply) == 1 && reply[0] == "started":
		return Outcome{State: StateStarted, Lease: lease}, nil
	case len(reply) == 1 && reply[0] == "in_progress":
		return Outcome{State: StateInProgress}, nil
	case len(reply) == 1 && reply[0] == "mismatch":
		return Outcome{State: StateMismatch}, nil
	case len(reply) == 4 && reply[0] == "completed":
		status, err := strconv.Atoi(reply[1])
		if err != nil {
			return Outcome{}, fmt.Errorf("idempotency begin: stored status %q: %w", reply[1], err)
		}
		return Outcome{
			State:    StateCompleted,
			Response: Response{Status: status, ContentType: reply[2], Body: []byte(reply[3])},
		}, nil
	default:
		return Outcome{}, fmt.Errorf("idempotency begin: unexpected reply %q", reply)
	}
}

// Complete menyimpan hasil request untuk diputar ulang selama CompletedTTL.
// Mengembalikan ErrLeaseLost bila catatan sudah bukan milik lease ini.
func (s *Store) Complete(ctx context.Context, key Key, lease string, response Response) error {
	saved, err := completeScript.Run(ctx, s.client, []string{redisKey(key)},
		lease, response.Status, response.ContentType, response.Body, CompletedTTL.Milliseconds()).Int()
	if err != nil {
		return fmt.Errorf("idempotency complete: %w", err)
	}
	if saved == 0 {
		return ErrLeaseLost
	}
	return nil
}

// Release menghapus catatan "sedang diproses", supaya client bisa mencoba lagi. Dipakai
// untuk hasil yang tidak boleh diputar ulang (mis. 500). Mengembalikan ErrLeaseLost bila
// catatan sudah bukan milik lease ini.
func (s *Store) Release(ctx context.Context, key Key, lease string) error {
	deleted, err := releaseScript.Run(ctx, s.client, []string{redisKey(key)}, lease).Int()
	if err != nil {
		return fmt.Errorf("idempotency release: %w", err)
	}
	if deleted == 0 {
		return ErrLeaseLost
	}
	return nil
}

func redisKey(key Key) string {
	return keyPrefix + key.String()
}
