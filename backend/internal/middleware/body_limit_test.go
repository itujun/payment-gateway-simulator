package middleware

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
)

func TestBodyLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const limit = 10

	tests := []struct {
		name string
		body string
		// chunked menghapus Content-Length, seperti client yang mengirim body sedikit demi sedikit.
		chunked     bool
		wantStatus  int
		wantHandler bool
	}{
		{name: "under the limit", body: "12345", wantStatus: http.StatusOK, wantHandler: true},
		{name: "exactly the limit", body: strings.Repeat("a", limit), wantStatus: http.StatusOK, wantHandler: true},
		{name: "content length over the limit", body: strings.Repeat("a", limit+1), wantStatus: http.StatusRequestEntityTooLarge},
		{name: "chunked body over the limit", body: strings.Repeat("a", limit+1), chunked: true, wantStatus: http.StatusRequestEntityTooLarge, wantHandler: true},
		{name: "chunked body under the limit", body: "12345", chunked: true, wantStatus: http.StatusOK, wantHandler: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handlerRan := false
			router := gin.New()
			router.POST("/", BodyLimit(limit), func(c *gin.Context) {
				handlerRan = true
				body, err := io.ReadAll(c.Request.Body)
				if maxErr := (*http.MaxBytesError)(nil); errors.As(err, &maxErr) {
					c.Status(http.StatusRequestEntityTooLarge)
					return
				}
				if err != nil {
					t.Errorf("read body: %v", err)
				}
				if string(body) != tt.body {
					t.Errorf("handler read %q, want %q", body, tt.body)
				}
				c.Status(http.StatusOK)
			})

			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			if tt.chunked {
				request.ContentLength = -1
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if handlerRan != tt.wantHandler {
				t.Errorf("handler ran = %v, want %v", handlerRan, tt.wantHandler)
			}
			if !tt.wantHandler && !strings.Contains(recorder.Body.String(), apierror.CodePayloadTooLarge) {
				t.Errorf("body = %s, want code %s", recorder.Body.String(), apierror.CodePayloadTooLarge)
			}
		})
	}
}
