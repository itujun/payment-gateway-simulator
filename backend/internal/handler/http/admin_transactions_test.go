package httphandler

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/admin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/ledgerfilter"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const adminTransactionsPath = "/api/v1/admin/transactions"

func TestListAdminTransactions(t *testing.T) {
	at := time.Date(2026, 12, 3, 3, 0, 0, 500000000, time.UTC)
	walletID := uuid.MustParse("019a0000-0000-7000-8000-0000000000a1")
	merchantID := uuid.MustParse("019a0000-0000-7000-8000-0000000000b1")
	paymentID := uuid.MustParse("019a0000-0000-7000-8000-0000000000c1")
	service := &fakeAdminService{transactions: admin.TransactionPage{
		Transactions: []domain.AdminTransaction{
			{
				Transaction: domain.Transaction{
					ID: uuid.MustParse("019a0000-0000-7000-8000-000000000001"), MerchantID: &merchantID,
					Type: domain.TransactionPaymentIn, Amount: 2500050, BalanceAfter: 2500050,
					ReferenceID: uuid.MustParse("019a0000-0000-7000-8000-0000000000e1"), PaymentRequestID: &paymentID, CreatedAt: at,
				},
				OwnerEmail: "toko@example.com",
			},
			{
				Transaction: domain.Transaction{
					ID: uuid.MustParse("019a0000-0000-7000-8000-000000000002"), WalletID: &walletID,
					Type: domain.TransactionTransferOut, Amount: 1000, BalanceAfter: 0,
					ReferenceID: uuid.MustParse("019a0000-0000-7000-8000-0000000000e2"), CreatedAt: at,
				},
				OwnerEmail: "budi@example.com",
			},
		},
		NextCursor: "next-page",
	}}
	router, bearer := newAdminRouter(t, service, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, adminTransactionsPath+
		"?type=payment_in&type=transfer_out&wallet_id=w&merchant_id=m&from=2026-12-01T00:00:00%2B07:00&to=x&limit=2&cursor=abc", bearer)

	want := `{"data":[` +
		`{"id":"019a0000-0000-7000-8000-000000000001","type":"payment_in","direction":"credit","amount":"25000.50",` +
		`"balance_after":"25000.50","currency":"IDR","reference_id":"019a0000-0000-7000-8000-0000000000e1",` +
		`"payment_id":"019a0000-0000-7000-8000-0000000000c1",` +
		`"owner":{"kind":"merchant","id":"019a0000-0000-7000-8000-0000000000b1","email":"toko@example.com"},` +
		`"created_at":"2026-12-03T03:00:00.5Z"},` +
		`{"id":"019a0000-0000-7000-8000-000000000002","type":"transfer_out","direction":"debit","amount":"10.00",` +
		`"balance_after":"0.00","currency":"IDR","reference_id":"019a0000-0000-7000-8000-0000000000e2","payment_id":null,` +
		`"owner":{"kind":"wallet","id":"019a0000-0000-7000-8000-0000000000a1","email":"budi@example.com"},` +
		`"created_at":"2026-12-03T03:00:00.5Z"}` +
		`],"next_cursor":"next-page"}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// Query diteruskan mentah (from sudah di-decode dari %2B): usecase yang memeriksa semuanya.
	wantInput := admin.ListTransactionsInput{
		AdminUserID: adminUserID, WalletID: "w", MerchantID: "m",
		Input: ledgerfilter.Input{
			Types: []string{"payment_in", "transfer_out"}, From: "2026-12-01T00:00:00+07:00", To: "x", Limit: "2", Cursor: "abc",
		},
	}
	if service.transactionsWith == nil || !reflect.DeepEqual(*service.transactionsWith, wantInput) {
		t.Errorf("ListTransactions input = %+v, want %+v", service.transactionsWith, wantInput)
	}
}

// Halaman kosong tetap array, dan halaman terakhir mengirim next_cursor null.
func TestListAdminTransactions_EmptyLastPage(t *testing.T) {
	router, bearer := newAdminRouter(t, &fakeAdminService{}, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, adminTransactionsPath, bearer)

	if want := `{"data":[],"next_cursor":null}`; recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s, want 200 %s", recorder.Code, recorder.Body.String(), want)
	}
}

func TestListAdminTransactions_Errors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		// Pesan filter ledger sama persis dengan riwayat wallet.
		{"bad type", domain.ErrInvalidTransactionType, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"type harus salah satu dari: topup, topup_simulated, transfer_in, transfer_out, payment_in, payment_out, refund_in, refund_out"}}`},
		{"bad time range", domain.ErrInvalidTimeRange, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"from dan to harus timestamp RFC3339 dengan zona waktu, mis. \"2026-11-01T00:00:00+07:00\" (tanda + dikirim sebagai %2B), dan from harus sebelum to"}}`},
		{"bad limit", domain.ErrInvalidPageLimit, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"limit harus bilangan bulat 1 sampai 100"}}`},
		{"bad cursor", domain.ErrInvalidCursor, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"cursor tidak valid, muat ulang dari halaman pertama"}}`},
		{"bad owner id", admin.ErrInvalidOwnerID, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"wallet_id dan merchant_id harus UUID"}}`},
		{"both owners", admin.ErrConflictingOwnerFilter, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"Kirim salah satu saja: wallet_id atau merchant_id"}}`},
		{"admin gone", domain.ErrUserNotFound, http.StatusUnauthorized,
			`{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`},
		{"admin disabled", domain.ErrUserInactive, http.StatusForbidden,
			`{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`},
		{"database down", errors.New("connection refused"), http.StatusInternalServerError,
			`{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.ErrorLevel)
			// Dibungkus seperti error asli, supaya pemetaan memakai errors.Is.
			router, bearer := newAdminRouter(t, &fakeAdminService{err: fmt.Errorf("list: %w", tt.err)}, zap.New(core))

			recorder := serveWithToken(router, http.MethodGet, adminTransactionsPath, bearer)

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			// Hanya 500 yang dicatat sebagai error; kesalahan client bukan alarm.
			wantLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantLogs = 1
			}
			if got := logs.FilterMessage("list admin transactions failed").Len(); got != wantLogs {
				t.Errorf("error logs = %d, want %d", got, wantLogs)
			}
		})
	}
}
