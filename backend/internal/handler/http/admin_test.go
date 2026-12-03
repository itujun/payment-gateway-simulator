package httphandler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/admin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const adminUsersPath = "/api/v1/admin/users"

var adminUserID = uuid.MustParse("019a0000-0000-7000-8000-0000000000ad")

// fakeAdminService mencatat input setiap method dan mengembalikan hasil yang diatur. err dipakai
// bersama oleh ketiga daftar.
type fakeAdminService struct {
	page     admin.AccountPage
	err      error
	listWith *admin.ListAccountsInput

	transactions     admin.TransactionPage
	transactionsWith *admin.ListTransactionsInput

	webhooks     admin.WebhookPage
	webhooksWith *admin.ListWebhooksInput

	retryWebhook domain.AdminWebhook
	retryErr     error
	retryWith    *admin.RetryWebhookInput

	statusUser domain.User
	statusErr  error
	statusWith *admin.SetAccountStatusInput
}

func (f *fakeAdminService) ListTransactions(_ context.Context, in admin.ListTransactionsInput) (admin.TransactionPage, error) {
	f.transactionsWith = &in
	return f.transactions, f.err
}

func (f *fakeAdminService) ListWebhooks(_ context.Context, in admin.ListWebhooksInput) (admin.WebhookPage, error) {
	f.webhooksWith = &in
	return f.webhooks, f.err
}

func (f *fakeAdminService) RetryWebhook(_ context.Context, in admin.RetryWebhookInput) (domain.AdminWebhook, error) {
	f.retryWith = &in
	return f.retryWebhook, f.retryErr
}

func (f *fakeAdminService) SetAccountStatus(_ context.Context, in admin.SetAccountStatusInput) (domain.User, error) {
	f.statusWith = &in
	return f.statusUser, f.statusErr
}

func (f *fakeAdminService) ListAccounts(_ context.Context, in admin.ListAccountsInput) (admin.AccountPage, error) {
	f.listWith = &in
	return f.page, f.err
}

func newAdminRouter(t *testing.T, service *fakeAdminService, log *zap.Logger) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := newTestTokens(t)
	router, err := NewRouter(log, Dependencies{
		RateLimiter:  allowAll{},
		Idempotency:  alwaysStart{},
		Admin:        service,
		AccessTokens: tokens,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router, newBearerFor(t, tokens, adminUserID, domain.RoleAdmin)
}

func TestListAccounts(t *testing.T) {
	at := time.Date(2026, 12, 2, 3, 0, 0, 500000000, time.UTC)
	service := &fakeAdminService{page: admin.AccountPage{
		Accounts: []domain.Account{
			{
				ID: uuid.MustParse("019a0000-0000-7000-8000-000000000001"), Email: "budi@example.com", Role: domain.RoleUser,
				IsActive: true, CreatedAt: at, UpdatedAt: at,
				Wallet: &domain.AccountWallet{ID: uuid.MustParse("019a0000-0000-7000-8000-0000000000a1"), Balance: 150050},
			},
			{
				ID: uuid.MustParse("019a0000-0000-7000-8000-000000000002"), Email: "toko@example.com", Role: domain.RoleMerchant,
				CreatedAt: at, UpdatedAt: at.Add(time.Hour),
				Merchant: &domain.AccountMerchant{ID: uuid.MustParse("019a0000-0000-7000-8000-0000000000b1"), BusinessName: "TokoKopi", Balance: 2500000},
			},
			{
				ID: uuid.MustParse("019a0000-0000-7000-8000-000000000003"), Email: "admin@paywaysim.id", Role: domain.RoleAdmin,
				IsActive: true, CreatedAt: at, UpdatedAt: at,
			},
		},
		NextCursor: "next-page",
	}}
	router, bearer := newAdminRouter(t, service, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, adminUsersPath+"?role=user&q=Budi%25&limit=3&cursor=abc", bearer)

	want := `{"data":[` +
		`{"id":"019a0000-0000-7000-8000-000000000001","email":"budi@example.com","role":"user","is_active":true,` +
		`"created_at":"2026-12-02T03:00:00.5Z","updated_at":"2026-12-02T03:00:00.5Z",` +
		`"wallet":{"id":"019a0000-0000-7000-8000-0000000000a1","balance":"1500.50","currency":"IDR"},"merchant":null},` +
		`{"id":"019a0000-0000-7000-8000-000000000002","email":"toko@example.com","role":"merchant","is_active":false,` +
		`"created_at":"2026-12-02T03:00:00.5Z","updated_at":"2026-12-02T04:00:00.5Z","wallet":null,` +
		`"merchant":{"id":"019a0000-0000-7000-8000-0000000000b1","business_name":"TokoKopi","balance":"25000.00","currency":"IDR"}},` +
		`{"id":"019a0000-0000-7000-8000-000000000003","email":"admin@paywaysim.id","role":"admin","is_active":true,` +
		`"created_at":"2026-12-02T03:00:00.5Z","updated_at":"2026-12-02T03:00:00.5Z","wallet":null,"merchant":null}` +
		`],"next_cursor":"next-page"}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// Query diteruskan mentah (q sudah di-decode dari %25): usecase yang memeriksa dan menormalisasi.
	wantInput := admin.ListAccountsInput{AdminUserID: adminUserID, Role: "user", Query: "Budi%", Limit: "3", Cursor: "abc"}
	if service.listWith == nil || *service.listWith != wantInput {
		t.Errorf("ListAccounts input = %+v, want %+v", service.listWith, wantInput)
	}
}

// Halaman kosong tetap array, dan halaman terakhir mengirim next_cursor null.
func TestListAccounts_EmptyLastPage(t *testing.T) {
	router, bearer := newAdminRouter(t, &fakeAdminService{}, zap.NewNop())

	recorder := serveWithToken(router, http.MethodGet, adminUsersPath, bearer)

	if want := `{"data":[],"next_cursor":null}`; recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s, want 200 %s", recorder.Code, recorder.Body.String(), want)
	}
}

func TestListAccounts_Errors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"bad limit", domain.ErrInvalidPageLimit, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"limit harus bilangan bulat 1 sampai 100"}}`},
		{"bad cursor", domain.ErrInvalidCursor, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"cursor tidak valid, muat ulang dari halaman pertama"}}`},
		{"bad role", admin.ErrInvalidRoleFilter, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"role harus user, merchant, atau admin"}}`},
		{"query too long", admin.ErrInvalidEmailQuery, http.StatusBadRequest,
			`{"error":{"code":"VALIDATION_ERROR","message":"q maksimal 254 karakter"}}`},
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

			recorder := serveWithToken(router, http.MethodGet, adminUsersPath, bearer)

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			wantLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantLogs = 1
			}
			if got := logs.FilterMessage("list accounts failed").Len(); got != wantLogs {
				t.Errorf("error logs = %d, want %d", got, wantLogs)
			}
		})
	}
}

func TestListAccounts_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeAdminService{}
	router := gin.New()
	router.GET(adminUsersPath, (&adminHandler{admin: service}).listAccounts)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, adminUsersPath, nil))

	if recorder.Code != http.StatusInternalServerError || service.listWith != nil {
		t.Errorf("status = %d, listed %v; want 500 without calling the usecase", recorder.Code, service.listWith)
	}
}
