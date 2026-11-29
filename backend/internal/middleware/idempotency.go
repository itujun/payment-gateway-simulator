package middleware

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/logger"
	"go.uber.org/zap"
)

// IdempotencyHeader adalah header tempat client mengirim key-nya.
const IdempotencyHeader = "Idempotency-Key"

// ReplayedHeader menandai response yang diputar ulang dari catatan, bukan hasil proses baru.
const ReplayedHeader = "Idempotent-Replayed"

const (
	// unavailableRetryAfter: Redis mati biasanya tidak pulih dalam satu detik.
	unavailableRetryAfter = 5
	// inProgressRetryAfter: request pertama biasanya selesai dalam hitungan milidetik.
	inProgressRetryAfter = 1
)

// IdempotencyStore mencatat dan memutar ulang hasil request. Dipenuhi oleh *idempotency.Store.
type IdempotencyStore interface {
	Begin(ctx context.Context, key idempotency.Key, requestHash string) (idempotency.Outcome, error)
	Complete(ctx context.Context, key idempotency.Key, lease string, response idempotency.Response) error
	Release(ctx context.Context, key idempotency.Key, lease string) error
}

// referenceIDKey adalah tipe privat, jadi hanya package ini yang bisa mengisi reference ID.
type referenceIDKey struct{}

// Idempotency memastikan request dengan Idempotency-Key yang sama hanya diproses sekali.
// Request pertama diproses dan hasilnya disimpan; request berikutnya dengan key dan isi yang
// sama menerima hasil itu lagi tanpa memanggil handler.
//
// Berbeda dengan RateLimit, middleware ini fail closed: tanpa catatan, uang bisa terkirim dua
// kali, jadi request ditolak 503 bila Redis gagal. Wajib dipasang setelah Auth (subjek berasal
// dari login) dan rate limit. Endpoint yang tidak valid adalah bug penyusunan route, jadi
// langsung panic saat router dirakit.
func Idempotency(store IdempotencyStore, endpoint string, subject Subject) gin.HandlerFunc {
	if err := idempotency.ValidateEndpoint(endpoint); err != nil {
		panic("middleware: Idempotency got invalid endpoint " + strconv.Quote(endpoint))
	}

	return func(c *gin.Context) {
		ctx := c.Request.Context()
		log := logger.FromContext(ctx)

		value := c.GetHeader(IdempotencyHeader)
		if value == "" {
			apierror.Abort(c, http.StatusBadRequest, apierror.CodeIdempotencyKeyRequired, "Header Idempotency-Key wajib diisi")
			return
		}
		if idempotency.ValidateValue(value) != nil {
			apierror.Abort(c, http.StatusBadRequest, apierror.CodeInvalidIdempotencyKey,
				"Idempotency-Key harus 1-255 karakter ASCII tanpa spasi")
			return
		}

		owner, ok := subject(c)
		if !ok {
			// Tanpa pemilik, key dua user bisa bertabrakan. Ini bug penyusunan route.
			log.Error("idempotency subject missing", zap.String("endpoint", endpoint))
			apierror.Abort(c, http.StatusInternalServerError, apierror.CodeInternalError, apierror.MessageInternalError)
			return
		}
		key := idempotency.Key{Subject: owner, Endpoint: endpoint, Value: value}

		body, ok := readBody(c)
		if !ok {
			return
		}

		outcome, err := store.Begin(ctx, key, idempotency.RequestHash(routeParams(c), body))
		if err != nil {
			log.Error("idempotency begin failed", zap.String("endpoint", endpoint), zap.Error(err))
			c.Header("Retry-After", strconv.Itoa(unavailableRetryAfter))
			apierror.Abort(c, http.StatusServiceUnavailable, apierror.CodeServiceUnavailable,
				"Layanan sedang tidak tersedia, coba lagi nanti")
			return
		}

		switch outcome.State {
		case idempotency.StateStarted:
			process(c, store, key, outcome.Lease)
		case idempotency.StateCompleted:
			c.Header(ReplayedHeader, "true")
			c.Data(outcome.Response.Status, outcome.Response.ContentType, outcome.Response.Body)
			c.Abort()
		case idempotency.StateInProgress:
			c.Header("Retry-After", strconv.Itoa(inProgressRetryAfter))
			apierror.Abort(c, http.StatusConflict, apierror.CodeIdempotencyInProgress,
				"Request dengan Idempotency-Key ini masih diproses, coba lagi sebentar lagi")
		case idempotency.StateMismatch:
			apierror.Abort(c, http.StatusUnprocessableEntity, apierror.CodeIdempotencyKeyReused,
				apierror.MessageIdempotencyKeyReused)
		default:
			log.Error("idempotency unknown state", zap.Int("state", int(outcome.State)))
			apierror.Abort(c, http.StatusInternalServerError, apierror.CodeInternalError, apierror.MessageInternalError)
		}
	}
}

// ReferenceIDFrom mengembalikan reference_id (UUIDv5 dari key) yang diisi Idempotency.
// Handler menyimpannya ke database sebagai backstop UNIQUE bila Redis kehilangan catatan.
func ReferenceIDFrom(c *gin.Context) (uuid.UUID, bool) {
	value, exists := c.Get(referenceIDKey{})
	if !exists {
		return uuid.UUID{}, false
	}
	id, ok := value.(uuid.UUID)
	return id, ok
}

// readBody membaca seluruh body untuk sidik jari, lalu mengembalikannya supaya handler
// bisa membacanya lagi dari awal. Bila gagal, response error sudah ditulis.
func readBody(c *gin.Context) ([]byte, bool) {
	original := c.Request.Body
	data, err := io.ReadAll(original)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			apierror.Abort(c, http.StatusRequestEntityTooLarge, apierror.CodePayloadTooLarge, apierror.MessagePayloadTooLarge)
		} else {
			apierror.Abort(c, http.StatusBadRequest, apierror.CodeInvalidRequest, "Body request tidak bisa dibaca")
		}
		return nil, false
	}
	c.Request.Body = replayedBody{Reader: bytes.NewReader(data), Closer: original}
	return data, true
}

// process menjalankan handler, lalu menyimpan atau melepas catatan sesuai hasilnya.
// Response dikirim ke client lebih dulu, baru disimpan: retry yang datang dalam beberapa
// milidetik setelah sukses bisa menerima 409 dan perlu mencoba lagi.
//
// Bila handler panic, catatan tidak dilepas di sini; catatan hilang sendiri setelah
// ProcessingTTL dan client bisa mencoba lagi.
func process(c *gin.Context, store IdempotencyStore, key idempotency.Key, lease string) {
	c.Set(referenceIDKey{}, key.ReferenceID())
	recorder := &recordingWriter{ResponseWriter: c.Writer}
	c.Writer = recorder

	c.Next()

	// Client yang memutus koneksi membatalkan context request. Hasilnya tetap harus
	// disimpan, karena uangnya mungkin sudah berpindah.
	ctx := context.WithoutCancel(c.Request.Context())
	log := logger.FromContext(ctx)
	status := recorder.Status()

	var err error
	if replayable(status) {
		err = store.Complete(ctx, key, lease, idempotency.Response{
			Status:      status,
			ContentType: recorder.Header().Get("Content-Type"),
			Body:        recorder.body.Bytes(),
		})
	} else {
		err = store.Release(ctx, key, lease)
	}

	switch {
	case errors.Is(err, idempotency.ErrLeaseLost):
		// ProcessingTTL habis sebelum handler selesai; catatan sudah milik request lain.
		log.Warn("idempotency lease lost", zap.String("endpoint", key.Endpoint), zap.Int("status", status))
	case err != nil:
		log.Error("idempotency finish failed", zap.String("endpoint", key.Endpoint), zap.Int("status", status), zap.Error(err))
	}
}

// replayable: hanya hasil yang pasti sama bila diulang yang disimpan. 2xx berarti sukses,
// 422 berarti aturan bisnis menolak (mis. saldo kurang). Selain itu, misalnya 500 atau 409,
// catatan dilepas supaya client boleh mencoba lagi.
func replayable(status int) bool {
	return (status >= 200 && status < 300) || status == http.StatusUnprocessableEntity
}

// recordingWriter menyalin body response sambil tetap mengirimnya ke client.
type recordingWriter struct {
	gin.ResponseWriter
	body bytes.Buffer
}

func (w *recordingWriter) Write(data []byte) (int, error) {
	w.body.Write(data)
	return w.ResponseWriter.Write(data)
}

func (w *recordingWriter) WriteString(s string) (int, error) {
	w.body.WriteString(s)
	return w.ResponseWriter.WriteString(s)
}

// routeParams mengambil parameter route (mis. :id) sebagai map nama → nilai untuk sidik jari
// request. Route tanpa parameter menghasilkan map kosong.
func routeParams(c *gin.Context) map[string]string {
	params := make(map[string]string, len(c.Params))
	for _, p := range c.Params {
		params[p.Key] = p.Value
	}
	return params
}
