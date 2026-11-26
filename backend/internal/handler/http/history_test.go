package httphandler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// historyRouter merakit router asli dengan service palsu.
func historyRouter(t *testing.T, log *zap.Logger, service WalletService) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	router, err := NewRouter(log, Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, Wallet: service, AccessTokens: tokens})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	userID := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
	return router, newBearerFor(t, tokens, userID, domain.RoleUser)
}

func TestListTransactions(t *testing.T) {
	topupID := uuid.MustParse("019acb26-71c0-7b2e-b5a4-907b7c6d11a1")
	transferID := uuid.MustParse("019acb2d-2f47-7e88-9382-7e6f5a4b33b3")
	refTopup := uuid.MustParse("5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c")
	refTransfer := uuid.MustParse("6c3a1d4f-9e2b-5a5f-8d8c-3b7e9f1a2c4d")
	rows := []domain.Transaction{
		{
			ID: transferID, Type: domain.TransactionTransferOut, Amount: 2_500_050, BalanceAfter: 7_499_950,
			ReferenceID: refTransfer, CreatedAt: time.Date(2026, 11, 26, 3, 12, 30, 481200000, time.UTC),
		},
		{
			ID: topupID, Type: domain.TransactionTopupSimulated, Amount: 10_000_000, BalanceAfter: 10_000_000,
			ReferenceID: refTopup, CreatedAt: time.Date(2026, 11, 26, 3, 5, 0, 0, time.UTC),
		},
	}
	transferRow := `{"id":"019acb2d-2f47-7e88-9382-7e6f5a4b33b3","type":"transfer_out","direction":"debit",` +
		`"amount":"25000.50","balance_after":"74999.50","currency":"IDR",` +
		`"reference_id":"6c3a1d4f-9e2b-5a5f-8d8c-3b7e9f1a2c4d","created_at":"2026-11-26T03:12:30.4812Z"}`
	topupRow := `{"id":"019acb26-71c0-7b2e-b5a4-907b7c6d11a1","type":"topup_simulated","direction":"credit",` +
		`"amount":"100000.00","balance_after":"100000.00","currency":"IDR",` +
		`"reference_id":"5b2f0c3e-8d1a-5f4e-9c7b-2a6d8e0f1b3c","created_at":"2026-11-26T03:05:00Z"}`

	tests := []struct {
		name         string
		page         wallet.TransactionPage
		serviceErr   error
		wantStatus   int
		wantBody     string
		wantNoStore  bool
		wantErrorLog bool
	}{
		{
			name:        "page with more to come",
			page:        wallet.TransactionPage{Transactions: rows, NextCursor: "abc123"},
			wantStatus:  http.StatusOK,
			wantBody:    `{"data":[` + transferRow + `,` + topupRow + `],"next_cursor":"abc123"}`,
			wantNoStore: true,
		},
		{
			name:        "last page",
			page:        wallet.TransactionPage{Transactions: rows[1:]},
			wantStatus:  http.StatusOK,
			wantBody:    `{"data":[` + topupRow + `],"next_cursor":null}`,
			wantNoStore: true,
		},
		{
			// Array kosong, bukan null: client tidak perlu memeriksa dua bentuk.
			name:        "no transactions",
			wantStatus:  http.StatusOK,
			wantBody:    `{"data":[],"next_cursor":null}`,
			wantNoStore: true,
		},
		{
			name:       "unknown type",
			serviceErr: domain.ErrInvalidTransactionType,
			wantStatus: http.StatusBadRequest,
			wantBody: `{"error":{"code":"VALIDATION_ERROR","message":"type harus salah satu dari: topup, topup_simulated, ` +
				`transfer_in, transfer_out, payment_in, payment_out, refund_in, refund_out"}}`,
		},
		{
			name:       "invalid time range",
			serviceErr: domain.ErrInvalidTimeRange,
			wantStatus: http.StatusBadRequest,
			wantBody: `{"error":{"code":"VALIDATION_ERROR","message":"from dan to harus timestamp RFC3339 dengan zona waktu, ` +
				`mis. \"2026-11-01T00:00:00+07:00\" (tanda + dikirim sebagai %2B), dan from harus sebelum to"}}`,
		},
		{
			name:       "invalid limit",
			serviceErr: domain.ErrInvalidPageLimit,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"limit harus bilangan bulat 1 sampai 100"}}`,
		},
		{
			name:       "invalid cursor",
			serviceErr: domain.ErrInvalidCursor,
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"error":{"code":"VALIDATION_ERROR","message":"cursor tidak valid, muat ulang dari halaman pertama"}}`,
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
			service := &fakeWalletService{page: tt.page, err: tt.serviceErr}
			router, bearer := historyRouter(t, zap.New(core), service)

			recorder := serveWithToken(router, http.MethodGet, "/api/v1/wallet/transactions", bearer)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %s\nwant   %s", got, tt.wantBody)
			}
			if service.listCalls != 1 {
				t.Errorf("ListTransactions called %d times, want 1", service.listCalls)
			}
			if got := recorder.Header().Get("Cache-Control") == "no-store"; got != tt.wantNoStore {
				t.Errorf("Cache-Control no-store = %v, want %v", got, tt.wantNoStore)
			}
			if got := logs.FilterMessage("list transactions failed").Len() == 1; got != tt.wantErrorLog {
				t.Errorf("error logged = %v, want %v", got, tt.wantErrorLog)
			}
		})
	}
}

// Query string diteruskan apa adanya ke usecase; pemilik riwayat selalu dari access token.
func TestListTransactions_PassesQuery(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  wallet.ListTransactionsInput
	}{
		{name: "no query", query: "", want: wallet.ListTransactionsInput{}},
		{
			name: "every filter",
			// %2B adalah "+" yang di-encode; "+" mentah di query string dibaca sebagai spasi.
			query: "?type=transfer_in&type=transfer_out&from=2026-11-01T00:00:00%2B07:00&to=2026-12-01T00:00:00Z" +
				"&limit=5&cursor=abc123",
			want: wallet.ListTransactionsInput{
				Types: []string{"transfer_in", "transfer_out"},
				From:  "2026-11-01T00:00:00+07:00", To: "2026-12-01T00:00:00Z", Limit: "5", Cursor: "abc123",
			},
		},
		{
			// Dikunci sebagai test supaya perilaku URL ini tidak mengejutkan: usecase akan menolaknya.
			name:  "raw plus becomes a space",
			query: "?from=2026-11-01T00:00:00+07:00",
			want:  wallet.ListTransactionsInput{From: "2026-11-01T00:00:00 07:00"},
		},
		{
			name:  "owner in query is ignored",
			query: "?user_id=01a1c995-c582-745e-93f8-4493a1388c99&wallet_id=01a1c995-c582-745e-93f8-4493a1388c98",
			want:  wallet.ListTransactionsInput{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeWalletService{}
			router, bearer := historyRouter(t, zap.NewNop(), service)

			recorder := serveWithToken(router, http.MethodGet, "/api/v1/wallet/transactions"+tt.query, bearer)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", recorder.Code, recorder.Body.String())
			}

			got := service.gotList
			wantUser := uuid.MustParse("01a1c995-c582-745e-93f8-4493a1388c86")
			if got.UserID != wantUser {
				t.Errorf("user = %s, want the token owner %s", got.UserID, wantUser)
			}
			if !slices.Equal(got.Types, tt.want.Types) || got.From != tt.want.From || got.To != tt.want.To ||
				got.Limit != tt.want.Limit || got.Cursor != tt.want.Cursor {
				t.Errorf("input = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// Tanpa Auth tidak ada identitas, jadi handler menolak dengan 500 (bug server), bukan 401.
func TestListTransactions_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeWalletService{}
	router := gin.New()
	router.GET("/wallet/transactions", (&walletHandler{wallets: service}).listTransactions)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/wallet/transactions", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if service.listCalls != 0 {
		t.Errorf("ListTransactions called %d times, want 0", service.listCalls)
	}
}
