package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		incoming   string
		wantReused bool
	}{
		{name: "generates an id when the header is missing"},
		{name: "reuses a valid id", incoming: "trace-123_abc.1", wantReused: true},
		{name: "reuses an id at the length limit", incoming: strings.Repeat("a", 64), wantReused: true},
		{name: "replaces an id that is too long", incoming: strings.Repeat("a", 65)},
		{name: "replaces an id with a line break", incoming: "abc\nfake log line"},
		{name: "replaces an id with spaces", incoming: "abc def"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen string
			router := gin.New()
			router.Use(RequestID())
			router.GET("/", func(c *gin.Context) { seen = c.GetString(requestIDKey) })

			request := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.incoming != "" {
				request.Header.Set(RequestIDHeader, tt.incoming)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			got := recorder.Header().Get(RequestIDHeader)
			if got != seen {
				t.Errorf("response id = %q, handler saw %q", got, seen)
			}
			if tt.wantReused {
				if got != tt.incoming {
					t.Errorf("id = %q, want %q", got, tt.incoming)
				}
				return
			}
			if err := uuid.Validate(got); err != nil {
				t.Errorf("id = %q, want a generated UUID: %v", got, err)
			}
		})
	}
}
