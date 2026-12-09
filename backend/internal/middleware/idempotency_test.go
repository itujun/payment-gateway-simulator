package middleware

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const (
	transferPath = "/api/v1/wallet/transfer"
	transferBody = `{"to":"sari@example.com","amount":"10000.00"}`
	testKey      = "key-1"
	testLease    = "lease-1"
)

// fakeStore pengganti Redis: mengembalikan hasil yang sudah ditentukan dan mencatat panggilan.
type fakeStore struct {
	outcome   idempotency.Outcome
	beginErr  error
	finishErr error

	begins    []beginCall
	completes []finishCall
	releases  []finishCall
}

type beginCall struct {
	key  idempotency.Key
	hash string
}

type finishCall struct {
	key      idempotency.Key
	lease    string
	response idempotency.Response
	ctxErr   error
}

func (s *fakeStore) Begin(_ context.Context, key idempotency.Key, requestHash string) (idempotency.Outcome, error) {
	s.begins = append(s.begins, beginCall{key: key, hash: requestHash})
	return s.outcome, s.beginErr
}

func (s *fakeStore) Complete(ctx context.Context, key idempotency.Key, lease string, response idempotency.Response) error {
	s.completes = append(s.completes, finishCall{key: key, lease: lease, response: response, ctxErr: ctx.Err()})
	return s.finishErr
}

func (s *fakeStore) Release(ctx context.Context, key idempotency.Key, lease string) error {
	s.releases = append(s.releases, finishCall{key: key, lease: lease, ctxErr: ctx.Err()})
	return s.finishErr
}

var started = idempotency.Outcome{State: idempotency.StateStarted, Lease: testLease}

// idempotencyRouter memasang Idempotency di depan handler. ok false meniru route tanpa Auth.
func idempotencyRouter(core zapcore.Core, store IdempotencyStore, subjectOK bool, handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST(transferPath, withLogger(core), BodyLimit(64),
		Idempotency(store, "wallet-transfer", fixedSubject("user-1", subjectOK)), handler)
	return router
}

func transferRequest(key, body string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, transferPath, strings.NewReader(body))
	if key != "" {
		request.Header.Set(IdempotencyHeader, key)
	}
	return request
}

func errorBody(code, message string) string {
	return `{"error":{"code":"` + code + `","message":"` + message + `"}}`
}

func TestIdempotency_RejectsBeforeStore(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		body       string
		subjectOK  bool
		wantStatus int
		wantCode   string
	}{
		{name: "missing key", body: transferBody, subjectOK: true, wantStatus: http.StatusBadRequest, wantCode: "IDEMPOTENCY_KEY_REQUIRED"},
		{name: "key with space", key: "key 1", body: transferBody, subjectOK: true, wantStatus: http.StatusBadRequest, wantCode: "INVALID_IDEMPOTENCY_KEY"},
		{name: "key too long", key: strings.Repeat("k", 256), body: transferBody, subjectOK: true, wantStatus: http.StatusBadRequest, wantCode: "INVALID_IDEMPOTENCY_KEY"},
		{name: "no subject", key: testKey, body: transferBody, wantStatus: http.StatusInternalServerError, wantCode: "INTERNAL_ERROR"},
		{name: "body too large", key: testKey, body: strings.Repeat("x", 65), subjectOK: true, wantStatus: http.StatusRequestEntityTooLarge, wantCode: "PAYLOAD_TOO_LARGE"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			store := &fakeStore{outcome: started}
			handlerRan := false
			router := idempotencyRouter(core, store, tt.subjectOK, func(*gin.Context) { handlerRan = true })

			recorder := httptest.NewRecorder()
			request := transferRequest(tt.key, tt.body)
			// Tanpa Content-Length, BodyLimit baru memotong saat body dibaca middleware.
			request.ContentLength = -1
			router.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), `"code":"`+tt.wantCode+`"`) {
				t.Errorf("body = %s, want code %s", recorder.Body.String(), tt.wantCode)
			}
			if handlerRan || len(store.begins) != 0 {
				t.Errorf("handler ran = %v, Begin calls = %d, want neither", handlerRan, len(store.begins))
			}
			if tt.name == "no subject" && logs.FilterMessage("idempotency subject missing").Len() != 1 {
				t.Errorf("want log for missing subject, got %v", logs.All())
			}
		})
	}
}

func TestIdempotency_BeginFailureFailsClosed(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	store := &fakeStore{beginErr: errors.New("connection refused")}
	handlerRan := false
	router := idempotencyRouter(core, store, true, func(*gin.Context) { handlerRan = true })

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, transferRequest(testKey, transferBody))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
	if want := errorBody("SERVICE_UNAVAILABLE", "Layanan sedang tidak tersedia, coba lagi nanti"); recorder.Body.String() != want {
		t.Errorf("body = %s, want %s", recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After = %q, want 5", got)
	}
	if handlerRan {
		t.Error("handler ran although Redis failed")
	}
	if logs.FilterMessage("idempotency begin failed").FilterLevelExact(zapcore.ErrorLevel).Len() != 1 {
		t.Errorf("want one error log, got %v", logs.All())
	}
}

func TestIdempotency_ExistingRecordRejects(t *testing.T) {
	tests := []struct {
		name           string
		state          idempotency.State
		wantStatus     int
		wantBody       string
		wantRetryAfter string
	}{
		{name: "in progress", state: idempotency.StateInProgress, wantStatus: http.StatusConflict, wantRetryAfter: "1",
			wantBody: errorBody("IDEMPOTENCY_IN_PROGRESS", "Request dengan Idempotency-Key ini masih diproses, coba lagi sebentar lagi")},
		{name: "mismatch", state: idempotency.StateMismatch, wantStatus: http.StatusUnprocessableEntity,
			wantBody: errorBody("IDEMPOTENCY_KEY_REUSED", "Idempotency-Key sudah dipakai untuk request dengan isi berbeda")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, _ := observer.New(zapcore.DebugLevel)
			store := &fakeStore{outcome: idempotency.Outcome{State: tt.state}}
			handlerRan := false
			router := idempotencyRouter(core, store, true, func(*gin.Context) { handlerRan = true })

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, transferRequest(testKey, transferBody))

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if recorder.Body.String() != tt.wantBody {
				t.Errorf("body = %s, want %s", recorder.Body.String(), tt.wantBody)
			}
			if got := recorder.Header().Get("Retry-After"); got != tt.wantRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tt.wantRetryAfter)
			}
			if handlerRan || len(store.completes)+len(store.releases) != 0 {
				t.Errorf("handler ran = %v, finish calls = %d, want none", handlerRan, len(store.completes)+len(store.releases))
			}
		})
	}
}

func TestIdempotency_CompletedReplays(t *testing.T) {
	core, _ := observer.New(zapcore.DebugLevel)
	stored := idempotency.Response{Status: http.StatusCreated, ContentType: "application/json; charset=utf-8", Body: []byte(`{"id":"trx-1"}`)}
	store := &fakeStore{outcome: idempotency.Outcome{State: idempotency.StateCompleted, Response: stored}}
	handlerRan := false
	router := idempotencyRouter(core, store, true, func(*gin.Context) { handlerRan = true })

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, transferRequest(testKey, transferBody))

	if recorder.Code != stored.Status {
		t.Errorf("status = %d, want %d", recorder.Code, stored.Status)
	}
	if got := recorder.Header().Get("Content-Type"); got != stored.ContentType {
		t.Errorf("Content-Type = %q, want %q", got, stored.ContentType)
	}
	if !bytes.Equal(recorder.Body.Bytes(), stored.Body) {
		t.Errorf("body = %s, want %s", recorder.Body.String(), stored.Body)
	}
	if got := recorder.Header().Get(ReplayedHeader); got != "true" {
		t.Errorf("%s = %q, want true", ReplayedHeader, got)
	}
	if handlerRan {
		t.Error("handler ran for a completed request")
	}
}

func TestIdempotency_StartedRunsHandlerThenFinishes(t *testing.T) {
	tests := []struct {
		status       int
		wantComplete bool
	}{
		{status: http.StatusOK, wantComplete: true},
		{status: http.StatusCreated, wantComplete: true},
		{status: http.StatusUnprocessableEntity, wantComplete: true},
		{status: http.StatusBadRequest},
		{status: http.StatusConflict},
		{status: http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			core, _ := observer.New(zapcore.DebugLevel)
			store := &fakeStore{outcome: started}
			var handlerBody []byte
			var referenceID string
			router := idempotencyRouter(core, store, true, func(c *gin.Context) {
				handlerBody, _ = io.ReadAll(c.Request.Body)
				if id, ok := ReferenceIDFrom(c); ok {
					referenceID = id.String()
				}
				c.JSON(tt.status, gin.H{"status": tt.status})
			})

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, transferRequest(testKey, transferBody))

			wantKey := idempotency.Key{Subject: "user-1", Endpoint: "wallet-transfer", Value: testKey}
			if len(store.begins) != 1 || store.begins[0].key != wantKey ||
				store.begins[0].hash != idempotency.RequestHash(nil, []byte(transferBody)) {
				t.Fatalf("Begin calls = %+v, want one with key %+v and the request hash", store.begins, wantKey)
			}
			if string(handlerBody) != transferBody {
				t.Errorf("handler read body %q, want %q", handlerBody, transferBody)
			}
			if referenceID != wantKey.ReferenceID().String() {
				t.Errorf("ReferenceIDFrom = %q, want %q", referenceID, wantKey.ReferenceID())
			}
			if recorder.Code != tt.status || recorder.Header().Get(ReplayedHeader) != "" {
				t.Errorf("client got status %d, replayed header %q; want %d without header",
					recorder.Code, recorder.Header().Get(ReplayedHeader), tt.status)
			}

			if !tt.wantComplete {
				if len(store.completes) != 0 || len(store.releases) != 1 || store.releases[0].key != wantKey || store.releases[0].lease != testLease {
					t.Fatalf("completes = %+v, releases = %+v, want one Release with the lease", store.completes, store.releases)
				}
				return
			}
			if len(store.releases) != 0 || len(store.completes) != 1 {
				t.Fatalf("completes = %d, releases = %d, want one Complete", len(store.completes), len(store.releases))
			}
			got := store.completes[0]
			want := idempotency.Response{Status: tt.status, ContentType: "application/json; charset=utf-8", Body: recorder.Body.Bytes()}
			if got.key != wantKey || got.lease != testLease || got.response.Status != want.Status ||
				got.response.ContentType != want.ContentType || !bytes.Equal(got.response.Body, want.Body) {
				t.Errorf("Complete(%+v, %q, %+v), want (%+v, %q, %+v)", got.key, got.lease, got.response, wantKey, testLease, want)
			}
		})
	}
}

// gin.ResponseWriter punya dua jalan menulis body: Write (dipakai c.JSON, c.String) dan WriteString
// (dipakai io.WriteString). Bagian dari jalan mana pun wajib ikut disimpan, supaya replay sama persis.
func TestIdempotency_RecordsWriteString(t *testing.T) {
	core, _ := observer.New(zapcore.DebugLevel)
	store := &fakeStore{outcome: started}
	router := idempotencyRouter(core, store, true, func(c *gin.Context) {
		c.Status(http.StatusCreated)
		_, _ = io.WriteString(c.Writer, "created:")
		_, _ = c.Writer.Write([]byte("trx-1"))
	})

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, transferRequest(testKey, transferBody))

	if got := recorder.Body.String(); got != "created:trx-1" {
		t.Fatalf("client body = %q, want %q", got, "created:trx-1")
	}
	if len(store.completes) != 1 {
		t.Fatalf("completes = %d, want 1", len(store.completes))
	}
	if got := store.completes[0].response.Body; !bytes.Equal(got, recorder.Body.Bytes()) {
		t.Errorf("stored body = %q, want what the client got (%q)", got, recorder.Body.String())
	}
}

func TestIdempotency_FinishIgnoresClientCancel(t *testing.T) {
	for _, status := range []int{http.StatusCreated, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			core, _ := observer.New(zapcore.DebugLevel)
			store := &fakeStore{outcome: started}
			ctx, cancel := context.WithCancel(context.Background())
			router := idempotencyRouter(core, store, true, func(c *gin.Context) {
				cancel() // client memutus koneksi saat handler masih bekerja
				c.Status(status)
			})

			router.ServeHTTP(httptest.NewRecorder(), transferRequest(testKey, transferBody).WithContext(ctx))

			calls := append(store.completes, store.releases...)
			if len(calls) != 1 || calls[0].ctxErr != nil {
				t.Errorf("finish calls = %+v, want one with a live context", calls)
			}
		})
	}
}

func TestIdempotency_FinishErrorsAreLogged(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantLog   string
		wantLevel zapcore.Level
	}{
		{name: "lease lost", err: idempotency.ErrLeaseLost, wantLog: "idempotency lease lost", wantLevel: zapcore.WarnLevel},
		{name: "redis failure", err: errors.New("connection refused"), wantLog: "idempotency finish failed", wantLevel: zapcore.ErrorLevel},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			store := &fakeStore{outcome: started, finishErr: tt.err}
			router := idempotencyRouter(core, store, true, func(c *gin.Context) { c.JSON(http.StatusCreated, gin.H{"id": "trx-1"}) })

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, transferRequest(testKey, transferBody))

			// Response sudah terkirim; kegagalan menyimpan tidak mengubahnya.
			if recorder.Code != http.StatusCreated {
				t.Errorf("status = %d, want 201", recorder.Code)
			}
			if logs.FilterMessage(tt.wantLog).FilterLevelExact(tt.wantLevel).Len() != 1 {
				t.Errorf("want one %s log %q, got %v", tt.wantLevel, tt.wantLog, logs.All())
			}
		})
	}
}

func TestIdempotency_InvalidEndpointPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Idempotency with an invalid endpoint did not panic")
		}
	}()
	Idempotency(&fakeStore{}, "wallet:transfer", ByUser)
}

func TestReferenceIDFrom_Missing(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	if _, ok := ReferenceIDFrom(c); ok {
		t.Error("ReferenceIDFrom without Idempotency returned ok")
	}
}

// Sidik jari request tidak memakai path lengkap: dua pintu dengan nama endpoint yang sama (mis.
// create payment lewat API key dan dashboard) harus saling memutar ulang. Parameter route tetap
// ikut, jadi key yang sama untuk invoice lain dikenali sebagai request lain.
func TestIdempotency_HashUsesRouteParamsNotPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	core, _ := observer.New(zapcore.DebugLevel)
	store := &fakeStore{outcome: started}
	guard := Idempotency(store, "payment-create", fixedSubject("user-1", true))
	ok := func(c *gin.Context) { c.Status(http.StatusCreated) }
	router := gin.New()
	router.POST("/api/v1/payments", withLogger(core), guard, ok)
	router.POST("/api/v1/merchant/payments", withLogger(core), guard, ok)
	router.POST("/api/v1/payments/:id/refund", withLogger(core), guard, ok)

	send := func(path, body string) string {
		t.Helper()
		store.begins = nil
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		request.Header.Set(IdempotencyHeader, testKey)
		router.ServeHTTP(httptest.NewRecorder(), request)
		if len(store.begins) != 1 {
			t.Fatalf("%s: Begin calls = %d, want 1", path, len(store.begins))
		}
		return store.begins[0].hash
	}

	body := `{"amount":"25000.50"}`
	if send("/api/v1/payments", body) != send("/api/v1/merchant/payments", body) {
		t.Error("same key and body through two doors give different hashes; a retry through the other door would get 422")
	}
	if send("/api/v1/payments/11111111-1111-7111-8111-111111111111/refund", "") ==
		send("/api/v1/payments/22222222-2222-7222-8222-222222222222/refund", "") {
		t.Error("different :id gives the same hash; the second invoice would get the first invoice's response")
	}
}
