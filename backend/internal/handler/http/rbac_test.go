package httphandler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"go.uber.org/zap"
)

// policy adalah aturan akses satu route. roles kosong berarti public (tanpa login).
// Untuk route khusus role tertentu, tulis policy{roles: []domain.Role{domain.RoleUser}}.
type policy struct {
	roles []domain.Role
}

var allRoles = []domain.Role{domain.RoleUser, domain.RoleMerchant, domain.RoleAdmin}

var (
	public        = policy{}
	authenticated = policy{roles: allRoles}
)

// routePolicy adalah daftar resmi siapa boleh memanggil route apa. Setiap route di router
// wajib ada di sini: TestRoutePolicy_CoversEveryRoute gagal bila ada yang terlewat, dan
// TestRoutePolicy_Enforced membuktikan router benar-benar menegakkannya.
var routePolicy = map[string]policy{
	"GET /api/v1/health":                  public,
	"GET /api/v1/ready":                   public,
	"POST /api/v1/auth/register":          public,
	"POST /api/v1/auth/register/merchant": public,
	"POST /api/v1/auth/login":             public,
	"POST /api/v1/auth/refresh":           public,
	"GET /api/v1/me":                      authenticated,
}

func TestRoutePolicy_CoversEveryRoute(t *testing.T) {
	router := newPolicyRouter(t, newTestTokens(t))

	registered := map[string]bool{}
	for _, route := range router.Routes() {
		key := route.Method + " " + route.Path
		registered[key] = true
		if _, ok := routePolicy[key]; !ok {
			t.Errorf("route %s has no entry in routePolicy", key)
		}
	}
	for key := range routePolicy {
		if !registered[key] {
			t.Errorf("routePolicy lists %s, but the router has no such route", key)
		}
	}
}

func TestRoutePolicy_Enforced(t *testing.T) {
	tokens := newTestTokens(t)
	router := newPolicyRouter(t, tokens)

	for key, p := range routePolicy {
		method, path, _ := strings.Cut(key, " ")
		path = concretePath(path)

		t.Run(key+" without token", func(t *testing.T) {
			recorder := serveWithToken(router, method, path, "")
			code := errorCode(t, recorder)
			if len(p.roles) == 0 {
				if isGuardCode(code) {
					t.Errorf("public route rejected by the auth guard: status %d, code %q", recorder.Code, code)
				}
				return
			}
			if recorder.Code != http.StatusUnauthorized || code != apierror.CodeUnauthorized {
				t.Errorf("status %d, code %q; want %d %q", recorder.Code, code, http.StatusUnauthorized, apierror.CodeUnauthorized)
			}
		})

		if len(p.roles) == 0 {
			continue
		}
		for _, role := range allRoles {
			t.Run(key+" as "+string(role), func(t *testing.T) {
				recorder := serveWithToken(router, method, path, newBearer(t, tokens, role))
				code := errorCode(t, recorder)
				if slices.Contains(p.roles, role) {
					if isGuardCode(code) {
						t.Errorf("allowed role rejected: status %d, code %q", recorder.Code, code)
					}
					return
				}
				if recorder.Code != http.StatusForbidden || code != apierror.CodeForbidden {
					t.Errorf("status %d, code %q; want %d %q", recorder.Code, code, http.StatusForbidden, apierror.CodeForbidden)
				}
			})
		}
	}
}

// newPolicyRouter merakit router asli dengan fake service: yang diuji hanya penjaga route,
// jadi hasil handler di belakangnya tidak penting.
func newPolicyRouter(t *testing.T, tokens *token.Manager) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router, err := NewRouter(zap.NewNop(), Dependencies{Auth: &fakeAuthService{}, AccessTokens: tokens})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router
}

func newTestTokens(t *testing.T) *token.Manager {
	t.Helper()
	manager, err := token.NewManager(bytes.Repeat([]byte{7}, token.SecretSize))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return manager
}

// newBearer membuat nilai header Authorization untuk user acak dengan role tertentu.
func newBearer(t *testing.T, tokens *token.Manager, role domain.Role) string {
	t.Helper()
	return newBearerFor(t, tokens, uuid.New(), role)
}

func newBearerFor(t *testing.T, tokens *token.Manager, userID uuid.UUID, role domain.Role) string {
	t.Helper()
	accessToken, err := tokens.NewAccessToken(userID, role)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}
	return "Bearer " + accessToken.Token
}

func serveWithToken(router *gin.Engine, method, path, authorization string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

// concretePath mengganti parameter path (mis. ":id") dengan UUID, supaya route-nya bisa dipanggil.
func concretePath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if strings.HasPrefix(segment, ":") {
			segments[i] = uuid.NewString()
		}
	}
	return strings.Join(segments, "/")
}

// errorCode membaca error.code dari body; string kosong bila response bukan error.
func errorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %s", recorder.Body.String())
	}
	return body.Error.Code
}

// isGuardCode melaporkan apakah response ditulis oleh middleware Auth atau RequireRole.
func isGuardCode(code string) bool {
	return code == apierror.CodeUnauthorized || code == apierror.CodeForbidden
}
