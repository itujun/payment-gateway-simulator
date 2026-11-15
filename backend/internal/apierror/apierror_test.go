package apierror

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAbort(t *testing.T) {
	gin.SetMode(gin.TestMode)

	nextCalled := false
	router := gin.New()
	router.GET("/",
		func(c *gin.Context) { Abort(c, http.StatusForbidden, CodeForbidden, "Ditolak") },
		func(*gin.Context) { nextCalled = true },
	)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	if recorder.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
	if want := `{"error":{"code":"FORBIDDEN","message":"Ditolak"}}`; recorder.Body.String() != want {
		t.Errorf("body = %s, want %s", recorder.Body.String(), want)
	}
	if nextCalled {
		t.Error("handler after Abort was called")
	}
}
