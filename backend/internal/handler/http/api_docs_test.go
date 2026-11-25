package httphandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apidocs"
	"go.uber.org/zap"
)

func newDocsRouter(t *testing.T, enabled bool) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router, err := NewRouter(zap.NewNop(), Dependencies{RateLimiter: allowAll{}, Idempotency: alwaysStart{}, EnableAPIDocs: enabled})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router
}

func getPath(router *gin.Engine, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestAPIDocs_DisabledByDefault(t *testing.T) {
	router := newDocsRouter(t, false)

	for _, path := range []string{"/api/docs/", "/api/docs/index.html", "/api/docs/doc.json"} {
		recorder := getPath(router, path)
		if recorder.Code != http.StatusNotFound || errorCode(t, recorder) != codeNotFound {
			t.Errorf("%s: status %d, code %q; want 404 %q", path, recorder.Code, errorCode(t, recorder), codeNotFound)
		}
	}
}

func TestAPIDocs_Enabled(t *testing.T) {
	router := newDocsRouter(t, true)

	t.Run("folder redirects to the UI", func(t *testing.T) {
		recorder := getPath(router, "/api/docs/")
		if recorder.Code != http.StatusFound {
			t.Fatalf("status %d, want %d", recorder.Code, http.StatusFound)
		}
		if got := recorder.Header().Get("Location"); got != "/api/docs/index.html" {
			t.Errorf("Location = %q, want /api/docs/index.html", got)
		}
	})

	t.Run("serves the UI page", func(t *testing.T) {
		recorder := getPath(router, "/api/docs/index.html")
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "swagger-ui") {
			t.Errorf("status %d, body without swagger-ui", recorder.Code)
		}
	})

	t.Run("serves the generated spec", func(t *testing.T) {
		recorder := getPath(router, "/api/docs/doc.json")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", recorder.Code)
		}
		// Spec yang disajikan harus persis hasil make docs, bukan spec kosong milik instance lain.
		if want := apidocs.SwaggerInfo.ReadDoc(); recorder.Body.String() != want {
			t.Error("served spec differs from internal/apidocs")
		}
	})

	t.Run("nested path is not found", func(t *testing.T) {
		recorder := getPath(router, "/api/docs/x/index.html")
		if recorder.Code != http.StatusNotFound || errorCode(t, recorder) != codeNotFound {
			t.Errorf("status %d, code %q; want 404 %q", recorder.Code, errorCode(t, recorder), codeNotFound)
		}
	})
}

// TestAPIDocs_FirstRequestCannotBreakAssets: request pertama ke router baru berisi query yang
// meniru path lain. Tanpa penulisan ulang RequestURI, gin-swagger mencatat prefix yang salah
// dan aset UI berikutnya 404.
func TestAPIDocs_FirstRequestCannotBreakAssets(t *testing.T) {
	router := newDocsRouter(t, true)

	getPath(router, "/api/docs/index.html?x=/other/index.html")

	recorder := getPath(router, "/api/docs/swagger-ui.css")
	if recorder.Code != http.StatusOK {
		t.Errorf("swagger-ui.css after a crafted first request: status %d, want 200", recorder.Code)
	}
}
