package httphandler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

var statusTargetID = uuid.MustParse("019a0000-0000-7000-8000-000000000b0d")

func accountStatusPath(id string) string { return "/api/v1/admin/users/" + id + "/status" }

// patchStatus mengirim PATCH status dengan body apa adanya; body kosong berarti tanpa body.
func patchStatus(router *gin.Engine, bearer, id, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPatch, accountStatusPath(id), strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", bearer)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestSetAccountStatus(t *testing.T) {
	updated := time.Date(2026, 12, 2, 3, 0, 0, 500000000, time.UTC)
	service := &fakeAdminService{statusUser: domain.User{
		ID: statusTargetID, Email: "budi@example.com", Role: domain.RoleUser, IsActive: false,
		PasswordHash: "$argon2id$rahasia", UpdatedAt: updated,
	}}
	core, logs := observer.New(zapcore.InfoLevel)
	router, bearer := newAdminRouter(t, service, zap.New(core))

	recorder := patchStatus(router, bearer, statusTargetID.String(), `{"is_active":false}`)

	want := `{"id":"019a0000-0000-7000-8000-000000000b0d","email":"budi@example.com","role":"user",` +
		`"is_active":false,"updated_at":"2026-12-02T03:00:00.5Z"}`
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Errorf("response = %d %s\nwant 200 %s", recorder.Code, recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// Admin pemanggil dari token, target dari path.
	wantInput := admin.SetAccountStatusInput{AdminUserID: adminUserID, TargetUserID: statusTargetID, IsActive: false}
	if service.statusWith == nil || *service.statusWith != wantInput {
		t.Errorf("SetAccountStatus input = %+v, want %+v", service.statusWith, wantInput)
	}

	// Jejak audit tercatat di level info dengan pelaku, target, dan status baru.
	audit := logs.FilterMessage("admin changed account status")
	if audit.Len() != 1 {
		t.Fatalf("audit logs = %d, want 1", audit.Len())
	}
	entry := audit.All()[0]
	fields := entry.ContextMap()
	if entry.Level != zapcore.InfoLevel || fields["admin_id"] != adminUserID.String() ||
		fields["target_id"] != statusTargetID.String() || fields["is_active"] != false {
		t.Errorf("audit log = %v %v, want info with admin_id, target_id, is_active=false", entry.Level, fields)
	}
}

// Input yang salah ditolak sebelum usecase dipanggil.
func TestSetAccountStatus_RejectsBadInput(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		body     string
		wantBody string
	}{
		{"id not uuid", "bukan-uuid", `{"is_active":false}`,
			`{"error":{"code":"VALIDATION_ERROR","message":"ID akun harus UUID"}}`},
		{"is_active missing", statusTargetID.String(), `{}`,
			`{"error":{"code":"VALIDATION_ERROR","message":"is_active wajib diisi (true atau false)"}}`},
		{"is_active null", statusTargetID.String(), `{"is_active":null}`,
			`{"error":{"code":"VALIDATION_ERROR","message":"is_active wajib diisi (true atau false)"}}`},
		{"is_active as text", statusTargetID.String(), `{"is_active":"false"}`,
			`{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`},
		{"no body", statusTargetID.String(), ``,
			`{"error":{"code":"INVALID_REQUEST","message":"Body request harus berupa JSON yang valid"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeAdminService{}
			router, bearer := newAdminRouter(t, service, zap.NewNop())

			recorder := patchStatus(router, bearer, tt.id, tt.body)

			if recorder.Code != http.StatusBadRequest || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant 400 %s", recorder.Code, recorder.Body.String(), tt.wantBody)
			}
			if service.statusWith != nil {
				t.Error("usecase called for bad input")
			}
		})
	}
}

func TestSetAccountStatus_Errors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"target missing", admin.ErrAccountNotFound, http.StatusNotFound,
			`{"error":{"code":"USER_NOT_FOUND","message":"Akun tidak ditemukan"}}`},
		{"target is admin", domain.ErrAdminAccountProtected, http.StatusUnprocessableEntity,
			`{"error":{"code":"ADMIN_ACCOUNT_PROTECTED","message":"Status akun admin tidak bisa diubah lewat panel admin"}}`},
		{"caller gone", domain.ErrUserNotFound, http.StatusUnauthorized,
			`{"error":{"code":"UNAUTHORIZED","message":"Sesi tidak valid, silakan login ulang"}}`},
		{"caller disabled", domain.ErrUserInactive, http.StatusForbidden,
			`{"error":{"code":"ACCOUNT_DISABLED","message":"Akun dinonaktifkan"}}`},
		{"database down", errors.New("connection refused"), http.StatusInternalServerError,
			`{"error":{"code":"INTERNAL_ERROR","message":"Terjadi kesalahan pada server"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zapcore.InfoLevel)
			router, bearer := newAdminRouter(t, &fakeAdminService{statusErr: fmt.Errorf("set: %w", tt.err)}, zap.New(core))

			recorder := patchStatus(router, bearer, statusTargetID.String(), `{"is_active":true}`)

			if recorder.Code != tt.wantCode || recorder.Body.String() != tt.wantBody {
				t.Errorf("response = %d %s\nwant %d %s", recorder.Code, recorder.Body.String(), tt.wantCode, tt.wantBody)
			}
			wantErrorLogs := 0
			if tt.wantCode == http.StatusInternalServerError {
				wantErrorLogs = 1
			}
			if got := logs.FilterMessage("set account status failed").Len(); got != wantErrorLogs {
				t.Errorf("error logs = %d, want %d", got, wantErrorLogs)
			}
			// Status tidak berubah, jadi tidak boleh ada jejak audit.
			if got := logs.FilterMessage("admin changed account status").Len(); got != 0 {
				t.Errorf("audit logs = %d, want 0", got)
			}
		})
	}
}

func TestSetAccountStatus_WithoutAuthIsServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeAdminService{}
	router := gin.New()
	router.PATCH("/api/v1/admin/users/:id/status", (&adminHandler{admin: service}).setAccountStatus)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPatch, accountStatusPath(statusTargetID.String()),
		strings.NewReader(`{"is_active":false}`)))

	if recorder.Code != http.StatusInternalServerError || service.statusWith != nil {
		t.Errorf("status = %d, called %v; want 500 without calling the usecase", recorder.Code, service.statusWith)
	}
}
