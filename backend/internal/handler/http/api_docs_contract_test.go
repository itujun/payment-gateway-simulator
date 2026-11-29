package httphandler

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/apidocs"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
)

// Test di file ini mencocokkan dokumentasi API (hasil make docs) dengan routePolicy. routePolicy
// sudah dibuktikan sama dengan router asli (TestRoutePolicy_*), jadi cocok dengan routePolicy
// berarti docs juga cocok dengan router. Tanpa test ini, route tanpa anotasi tetap lolos CI:
// make docs hanya membaca komentar, jadi hasilnya tidak berubah.

// Nama security definition di doc.go: access token JWT dan API key merchant.
const (
	bearerAuth = "BearerAuth"
	apiKeyAuth = "APIKeyAuth"
)

type apiSpec struct {
	BasePath string                              `json:"basePath"`
	Paths    map[string]map[string]specOperation `json:"paths"`
}

type specOperation struct {
	Security   []map[string][]string   `json:"security"`
	Parameters []specParameter         `json:"parameters"`
	Responses  map[string]specResponse `json:"responses"`
}

type specParameter struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
}

type specResponse struct {
	Description string              `json:"description"`
	Headers     map[string]struct{} `json:"headers"`
}

// loadSpec membaca spec yang sama dengan yang disajikan di /api/docs/doc.json.
func loadSpec(t *testing.T) apiSpec {
	t.Helper()
	var spec apiSpec
	if err := json.Unmarshal([]byte(apidocs.SwaggerInfo.ReadDoc()), &spec); err != nil {
		t.Fatalf("parse API spec: %v", err)
	}
	return spec
}

// documentedRoutes memetakan setiap route routePolicy di bawah basePath ke kunci spec-nya,
// mis. "GET /api/v1/wallets/:id" → "get /wallets/{id}". Route di luar basePath (mis. halaman
// /api/docs) tidak bisa ditulis di spec, jadi tidak ikut.
func documentedRoutes(basePath string) map[string]string {
	routes := map[string]string{}
	for key := range routePolicy {
		method, path, _ := strings.Cut(key, " ")
		relative, ok := strings.CutPrefix(path, basePath+"/")
		if !ok {
			continue
		}
		routes[key] = strings.ToLower(method) + " /" + ginPathToSpec(relative)
	}
	return routes
}

// ginPathToSpec mengubah parameter path gaya Gin (":id") ke gaya OpenAPI ("{id}").
func ginPathToSpec(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if name, ok := strings.CutPrefix(segment, ":"); ok {
			segments[i] = "{" + name + "}"
		}
	}
	return strings.Join(segments, "/")
}

// operation mencari route di spec; ok false bila route belum dianotasi.
func (s apiSpec) operation(specKey string) (specOperation, bool) {
	method, path, _ := strings.Cut(specKey, " ")
	op, ok := s.Paths[path][method]
	return op, ok
}

func TestAPIDocs_CoversEveryRoute(t *testing.T) {
	spec := loadSpec(t)
	if spec.BasePath != apiPrefix {
		t.Fatalf("spec basePath = %q, want %q (see @BasePath in doc.go)", spec.BasePath, apiPrefix)
	}

	routes := documentedRoutes(spec.BasePath)
	documented := map[string]bool{}
	for key, specKey := range routes {
		documented[specKey] = true
		if _, ok := spec.operation(specKey); !ok {
			t.Errorf("%s is not in the API docs; add swag annotations to its handler, then run make docs", key)
		}
	}
	for path, methods := range spec.Paths {
		for method := range methods {
			if specKey := method + " " + path; !documented[specKey] {
				t.Errorf("API docs list %s, but the router has no such route", specKey)
			}
		}
	}
}

func TestAPIDocs_SecurityMatchesPolicy(t *testing.T) {
	spec := loadSpec(t)
	for key, specKey := range documentedRoutes(spec.BasePath) {
		op, ok := spec.operation(specKey)
		if !ok {
			continue // dilaporkan TestAPIDocs_CoversEveryRoute
		}
		p := routePolicy[key]
		wantBearer := len(p.roles) > 0 && !p.apiKey
		if hasBearer := hasSecurity(op, bearerAuth); hasBearer != wantBearer {
			t.Errorf("%s: @Security %s documented = %v, but the route accepts an access token = %v",
				key, bearerAuth, hasBearer, wantBearer)
		}
		if hasAPIKey := hasSecurity(op, apiKeyAuth); hasAPIKey != p.apiKey {
			t.Errorf("%s: @Security %s documented = %v, but the route accepts an API key = %v",
				key, apiKeyAuth, hasAPIKey, p.apiKey)
		}
	}
}

func TestAPIDocs_FailuresMatchPolicy(t *testing.T) {
	spec := loadSpec(t)
	for key, specKey := range documentedRoutes(spec.BasePath) {
		op, ok := spec.operation(specKey)
		if !ok {
			continue // dilaporkan TestAPIDocs_CoversEveryRoute
		}
		p := routePolicy[key]

		// Penolakan satpam Auth dan RequireRole wajib tertulis lengkap dengan kodenya.
		// Arah sebaliknya tidak dicek: route public juga boleh punya 401/403 sendiri (mis. login).
		if len(p.roles) > 0 && !documentsCode(op, "401", apierror.CodeUnauthorized) {
			t.Errorf("%s requires login: document @Failure 401 with %q", key, apierror.CodeUnauthorized)
		}
		if restrictsRoles(p) && !documentsCode(op, "403", apierror.CodeForbidden) {
			t.Errorf("%s is limited to roles %v: document @Failure 403 with %q", key, p.roles, apierror.CodeForbidden)
		}

		// 429 dicek dua arah: route tanpa rate limit juga tidak boleh mengaku dibatasi.
		limited := len(p.limits.rules) > 0
		if documented := documentsCode(op, "429", apierror.CodeRateLimited); documented != limited {
			t.Errorf("%s: @Failure 429 %q documented = %v, but the route is rate limited = %v",
				key, apierror.CodeRateLimited, documented, limited)
		}
		if _, hasRetryAfter := op.Responses["429"].Headers["Retry-After"]; limited && !hasRetryAfter {
			t.Errorf("%s: document @Header 429 {integer} Retry-After", key)
		}
	}
}

// idempotencyFailures adalah semua penolakan middleware Idempotency: status, kode error, dan
// apakah response itu membawa header Retry-After.
var idempotencyFailures = []struct {
	status     string
	code       string
	retryAfter bool
}{
	{"400", apierror.CodeIdempotencyKeyRequired, false},
	{"400", apierror.CodeInvalidIdempotencyKey, false},
	{"409", apierror.CodeIdempotencyInProgress, true},
	{"422", apierror.CodeIdempotencyKeyReused, false},
	{"503", apierror.CodeServiceUnavailable, true},
}

func TestAPIDocs_IdempotencyMatchesPolicy(t *testing.T) {
	spec := loadSpec(t)
	for key, specKey := range documentedRoutes(spec.BasePath) {
		op, ok := spec.operation(specKey)
		if !ok {
			continue // dilaporkan TestAPIDocs_CoversEveryRoute
		}
		idempotent := routePolicy[key].idempotency != ""

		// Dua arah: route tanpa Idempotency juga tidak boleh meminta header yang diabaikan.
		if documented := hasRequiredHeader(op, "Idempotency-Key"); documented != idempotent {
			t.Errorf("%s: @Param Idempotency-Key header required documented = %v, but the route uses Idempotency = %v",
				key, documented, idempotent)
		}
		if !idempotent {
			continue
		}
		for _, f := range idempotencyFailures {
			if !documentsCode(op, f.status, f.code) {
				t.Errorf("%s uses Idempotency: document @Failure %s with %q", key, f.status, f.code)
			}
			if _, has := op.Responses[f.status].Headers["Retry-After"]; f.retryAfter && !has {
				t.Errorf("%s: document @Header %s {integer} Retry-After", key, f.status)
			}
		}
	}
}

func hasRequiredHeader(op specOperation, name string) bool {
	for _, p := range op.Parameters {
		if p.In == "header" && p.Name == name && p.Required {
			return true
		}
	}
	return false
}

func hasSecurity(op specOperation, name string) bool {
	for _, requirement := range op.Security {
		if _, ok := requirement[name]; ok {
			return true
		}
	}
	return false
}

// documentsCode melaporkan apakah status tertulis di docs dan deskripsinya menyebut kode error itu,
// mis. "ACCOUNT_DISABLED or FORBIDDEN". Status saja tidak cukup: 403 bisa berarti hal lain.
func documentsCode(op specOperation, status, code string) bool {
	response, ok := op.Responses[status]
	return ok && strings.Contains(response.Description, code)
}

// restrictsRoles melaporkan apakah route hanya untuk sebagian role, sehingga bisa dijawab 403 FORBIDDEN.
// Route Payment API tidak pernah: APIKeyAuth selalu memasang role merchant, tanpa RequireRole.
func restrictsRoles(p policy) bool {
	if len(p.roles) == 0 || p.apiKey {
		return false
	}
	for _, role := range allRoles {
		if !slices.Contains(p.roles, role) {
			return true
		}
	}
	return false
}
