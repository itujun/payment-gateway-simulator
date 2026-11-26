package httphandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeWalletService mencatat apa yang diminta dan mengembalikan hasil yang disiapkan test.
// err dikembalikan oleh method mana pun yang dipanggil.
type fakeWalletService struct {
	wallet    domain.Wallet
	err       error
	gotUserID uuid.UUID
	calls     int

	transfer      domain.Transfer
	gotTransfer   wallet.TransferInput
	transferCalls int

	topup      domain.SimulatedTopup
	gotTopup   wallet.SimulatedTopupInput
	topupCalls int

	page      wallet.TransactionPage
	gotList   wallet.ListTransactionsInput
	listCalls int
}

func (f *fakeWalletService) GetWallet(_ context.Context, userID uuid.UUID) (domain.Wallet, error) {
	f.calls++
	f.gotUserID = userID
	return f.wallet, f.err
}

func (f *fakeWalletService) Transfer(_ context.Context, in wallet.TransferInput) (domain.Transfer, error) {
	f.transferCalls++
	f.gotTransfer = in
	if f.err != nil {
		return domain.Transfer{}, f.err
	}
	return f.transfer, nil
}

func (f *fakeWalletService) SimulatedTopup(_ context.Context, in wallet.SimulatedTopupInput) (domain.SimulatedTopup, error) {
	f.topupCalls++
	f.gotTopup = in
	if f.err != nil {
		return domain.SimulatedTopup{}, f.err
	}
	return f.topup, nil
}

func (f *fakeWalletService) ListTransactions(_ context.Context, in wallet.ListTransactionsInput) (wallet.TransactionPage, error) {
	f.listCalls++
	f.gotList = in
	if f.err != nil {
		return wallet.TransactionPage{}, f.err
	}
	return f.page, nil
}

func TestGetWallet(t *testing.T) {
	gin.SetMode(gin.TestMode)

	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	stored := domain.Wallet{
		ID:      uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c87"),
		UserID:  userID,
		Balance: 15_000_050,
	}

	tests := []struct {
		name         string
		serviceErr   error
		wantStatus   int
		wantBody     string
		wantNoStore  bool
		wantErrorLog bool
	}{
		{
			name:        "balance as decimal string",
			wantStatus:  http.StatusOK,
			wantBody:    `{"id":"01a1c995-c582-745e-93f8-4493a1388c87","balance":"150000.50","currency":"IDR"}`,
			wantNoStore: true,
		},
		{
			name:       "account no longer exists",
			serviceErr: domain.ErrWalletNotFound,
			wantStatus: http.StatusUnauthorized,
			wantBody:   `{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`,
		},
		{
			name:       "account disabled",
			serviceErr: domain.ErrUserInactive,
			wantStatus: http.StatusForbidden,
			wantBody:   `{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`,
		},
		{
			name:         "database error",
			serviceErr:   errors.New("connection refused"),
			wantStatus:   http.StatusInternalServerError,
			wantBody:     `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantErrorLog: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.InfoLevel)
			tokens := newTestTokens(t)
			service := &fakeWalletService{wallet: stored, err: tt.serviceErr}
			router, err := NewRouter(zap.New(core), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Wallet: service, AccessTokens: tokens})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := serveWithToken(router, http.MethodGet, "/api/v1/wallet", newBearerFor(t, tokens, userID, domain.RoleUser))

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			// Wallet yang dibaca harus milik pemilik token, bukan pilihan client.
			if service.calls != 1 || service.gotUserID != userID {
				t.Errorf("GetWallet called %d times with %v, want once with %v", service.calls, service.gotUserID, userID)
			}
			if got := recorder.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			if got := logs.FilterMessage("get wallet failed").Len() == 1; got != tt.wantErrorLog {
				t.Errorf("error logged = %v, want %v", got, tt.wantErrorLog)
			}
		})
	}
}

// Tanpa Auth tidak ada identitas, jadi handler menolak dengan 500 (bug server), bukan 401.
func TestGetWallet_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeWalletService{}
	router := gin.New()
	router.GET("/wallet", (&walletHandler{wallets: service}).get)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/wallet", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if service.calls != 0 {
		t.Errorf("GetWallet called %d times, want 0", service.calls)
	}
}

// postTransfer mengirim POST /api/v1/wallet/transfer dengan Idempotency-Key.
func postTransfer(router *gin.Engine, authorization, idempotencyKey, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/wallet/transfer", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Idempotency-Key", idempotencyKey)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestTransfer(t *testing.T) {
	gin.SetMode(gin.TestMode)

	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	result := domain.Transfer{
		ReferenceID:        uuid.MustParse("5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c"),
		SenderWalletID:     uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c87"),
		RecipientWalletID:  uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c88"),
		Amount:             5_000_000,
		SenderBalanceAfter: 10_000_050,
		CreatedAt:          time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC),
	}
	body := `{"to_wallet_id":"01a1c995-c582-745e-93f8-4493a1388c88","amount":"50000.00"}`

	tests := []struct {
		name         string
		serviceErr   error
		wantStatus   int
		wantBody     string
		wantNoStore  bool
		wantErrorLog bool
	}{
		{
			name:       "transfer recorded",
			wantStatus: http.StatusCreated,
			wantBody: `{"reference_id":"5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c",` +
				`"from_wallet_id":"01a1c995-c582-745e-93f8-4493a1388c87",` +
				`"to_wallet_id":"01a1c995-c582-745e-93f8-4493a1388c88",` +
				`"amount":"50000.00","balance_after":"100000.50","currency":"IDR",` +
				`"created_at":"2026-11-25T03:00:00Z"}`,
			wantNoStore: true,
		},
		{
			name:       "invalid amount format",
			serviceErr: domain.ErrInvalidMoney,
			wantStatus: http.StatusBadRequest,
			wantBody: `{"error":{"code":"VALIDATION_ERROR","message":` +
				`"Nominal harus angka rupiah tanpa tanda dan pemisah ribuan, maksimal dua desimal, mis. \"50000.00\""}}`,
		},
		{
			name:       "zero amount",
			serviceErr: domain.ErrInvalidAmount,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"Nominal transfer harus lebih dari nol"}}`,
		},
		{
			name:       "recipient not found",
			serviceErr: domain.ErrRecipientNotFound,
			wantStatus: http.StatusNotFound,
			wantBody:   `{"error":{"code":"RECIPIENT_NOT_FOUND","message":"Wallet tujuan tidak ditemukan"}}`,
		},
		{
			name:       "own wallet",
			serviceErr: domain.ErrSelfTransfer,
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   `{"error":{"code":"SELF_TRANSFER","message":"Tidak bisa transfer ke wallet sendiri"}}`,
		},
		{
			name:       "insufficient balance",
			serviceErr: domain.ErrInsufficientBalance,
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   `{"error":{"code":"INSUFFICIENT_BALANCE","message":"Saldo tidak mencukupi"}}`,
		},
		{
			name:       "recipient balance limit",
			serviceErr: domain.ErrBalanceLimitExceeded,
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   `{"error":{"code":"BALANCE_LIMIT_EXCEEDED","message":"Transfer melebihi batas saldo wallet tujuan"}}`,
		},
		{
			// Backstop database harus terlihat sama persis dengan penolakan middleware Idempotency.
			name:       "reference reused",
			serviceErr: domain.ErrReferenceReused,
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   `{"error":{"code":"IDEMPOTENCY_KEY_REUSED","message":"Idempotency-Key sudah dipakai untuk request dengan isi berbeda"}}`,
		},
		{
			name:       "account disabled",
			serviceErr: domain.ErrUserInactive,
			wantStatus: http.StatusForbidden,
			wantBody:   `{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`,
		},
		{
			name:       "account no longer exists",
			serviceErr: domain.ErrWalletNotFound,
			wantStatus: http.StatusUnauthorized,
			wantBody:   `{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`,
		},
		{
			name:         "database error",
			serviceErr:   errors.New("connection refused"),
			wantStatus:   http.StatusInternalServerError,
			wantBody:     `{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`,
			wantErrorLog: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.InfoLevel)
			tokens := newTestTokens(t)
			service := &fakeWalletService{transfer: result, err: tt.serviceErr}
			router, err := NewRouter(zap.New(core), Dependencies{
				RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Wallet: service, AccessTokens: tokens,
			})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := postTransfer(router, newBearerFor(t, tokens, userID, domain.RoleUser), "transfer-1", body)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
			if service.transferCalls != 1 {
				t.Errorf("Transfer called %d times, want 1", service.transferCalls)
			}
			if got := recorder.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			if got := logs.FilterMessage("transfer failed").Len() == 1; got != tt.wantErrorLog {
				t.Errorf("error logged = %v, want %v", got, tt.wantErrorLog)
			}
		})
	}
}

// Pengirim hanya dari token dan reference_id hanya dari Idempotency-Key. Field yang mencoba
// mengisi keduanya lewat body harus diabaikan.
func TestTransfer_SenderAndReferenceNotFromBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	service := &fakeWalletService{}
	router, err := NewRouter(zap.NewNop(), Dependencies{
		RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Wallet: service, AccessTokens: tokens,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	userID := uuid.New()
	recipient := uuid.New()
	other := uuid.NewString()
	body := `{"to_wallet_id":"` + recipient.String() + `","amount":"50000.5",` +
		`"sender_user_id":"` + other + `","from_wallet_id":"` + other + `","reference_id":"` + other + `"}`

	recorder := postTransfer(router, newBearerFor(t, tokens, userID, domain.RoleUser), "transfer-1", body)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	want := wallet.TransferInput{
		SenderUserID:      userID,
		RecipientWalletID: recipient,
		// Teks nominal diteruskan apa adanya; usecase yang membacanya.
		Amount: "50000.5",
		// Nama endpoint ditulis sebagai teks, bukan konstanta router, supaya salah ketik di router ketahuan.
		ReferenceID: idempotency.Key{Subject: userID.String(), Endpoint: "wallet-transfer", Value: "transfer-1"}.ReferenceID(),
	}
	if service.gotTransfer != want {
		t.Errorf("Transfer got %+v, want %+v", service.gotTransfer, want)
	}
}

// Body yang bentuknya salah ditolak sebelum usecase: nominal wajib string (bukan angka JSON,
// yang bisa dibulatkan client), dan wallet tujuan wajib UUID.
func TestTransfer_RejectsMalformedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recipient := uuid.NewString()
	tests := []struct {
		name string
		body string
	}{
		{name: "amount as number", body: `{"to_wallet_id":"` + recipient + `","amount":50000}`},
		{name: "recipient not a UUID", body: `{"to_wallet_id":"budi@example.com","amount":"50000"}`},
		{name: "not JSON", body: `to=budi&amount=50000`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := newTestTokens(t)
			service := &fakeWalletService{}
			router, err := NewRouter(zap.NewNop(), Dependencies{
				RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Wallet: service, AccessTokens: tokens,
			})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			recorder := postTransfer(router, newBearer(t, tokens, domain.RoleUser), "transfer-1", tt.body)

			if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != codeInvalidRequest {
				t.Errorf("status %d, body %s; want 400 %s", recorder.Code, recorder.Body.String(), codeInvalidRequest)
			}
			if service.transferCalls != 0 {
				t.Errorf("Transfer called %d times, want 0", service.transferCalls)
			}
		})
	}
}

// Tanpa Auth atau Idempotency, handler tidak tahu pengirim atau reference_id. Itu bug
// penyusunan route, jadi 500, dan uang tidak boleh dipindah.
func TestTransfer_WithoutAuthOrIdempotencyIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	tests := []struct {
		name       string
		middleware []gin.HandlerFunc
	}{
		{name: "without Auth and Idempotency"},
		{name: "without Idempotency", middleware: []gin.HandlerFunc{middleware.Auth(tokens)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeWalletService{}
			router := gin.New()
			handlers := append(tt.middleware, (&walletHandler{wallets: service}).transfer)
			router.POST("/api/v1/wallet/transfer", handlers...)

			body := `{"to_wallet_id":"` + uuid.NewString() + `","amount":"50000"}`
			recorder := postTransfer(router, newBearer(t, tokens, domain.RoleUser), "transfer-1", body)

			if recorder.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
			}
			if service.transferCalls != 0 {
				t.Errorf("Transfer called %d times, want 0", service.transferCalls)
			}
		})
	}
}
