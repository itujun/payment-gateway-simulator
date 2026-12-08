package httphandler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/apierror"
	"github.com/itujun/payment-gateway-simulator/backend/internal/credential"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/ratelimit"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"go.uber.org/zap"
)

// policy adalah aturan satu route: siapa boleh memanggil (roles), lewat kredensial apa (apiKey),
// jatah request-nya (limits), dan nama endpoint middleware Idempotency (idempotency, kosong bila
// tidak dipasang).
// roles kosong berarti public (tanpa login); route login memakai roles: allRoles,
// atau daftar role tertentu, mis. []domain.Role{domain.RoleUser}.
// apiKey true berarti route Payment API: hanya menerima API key merchant (APIKeyAuth), bukan
// access token JWT. Route seperti ini selalu roles: merchantOnly.
type policy struct {
	roles       []domain.Role
	apiKey      bool
	limits      limitPolicy
	idempotency string
}

// limitPolicy wajib diisi lewat limited atau exemptLimit, supaya setiap route
// memutuskan rate limit-nya secara sadar.
type limitPolicy struct {
	// rules adalah nama rule yang diperiksa, sesuai urutan di chain.
	rules []string
	// exemptReason menjelaskan kenapa route ini tidak dibatasi.
	exemptReason string
}

func limited(rules ...string) limitPolicy { return limitPolicy{rules: rules} }

func exemptLimit(reason string) limitPolicy { return limitPolicy{exemptReason: reason} }

var (
	allRoles     = []domain.Role{domain.RoleUser, domain.RoleMerchant, domain.RoleAdmin}
	merchantOnly = []domain.Role{domain.RoleMerchant}
	adminOnly    = []domain.Role{domain.RoleAdmin}
)

// routePolicy adalah daftar resmi aturan setiap route. Setiap route di router wajib ada di sini:
// TestRoutePolicy_CoversEveryRoute gagal bila ada yang terlewat, sedangkan TestRoutePolicy_Enforced,
// TestRoutePolicy_LimitsEnforced, dan TestRoutePolicy_IdempotencyEnforced membuktikan router
// benar-benar menegakkannya.
// Nama rule dan endpoint ditulis ulang sebagai teks, tidak mengambil dari rate_limits.go dan
// router.go, supaya daftar ini tetap menjadi pembanding yang terpisah dari kode yang diuji.
var routePolicy = map[string]policy{
	"GET /api/v1/health":                  {limits: exemptLimit("probe monitoring, tanpa data user")},
	"GET /api/v1/ready":                   {limits: exemptLimit("probe monitoring, hanya ping PostgreSQL dan Redis")},
	"GET /api/v1/config":                  {limits: exemptLimit("jawaban tetap dari memori tanpa DB/Redis, di-cache 60 detik")},
	"POST /api/v1/auth/register":          {limits: limited("register-ip")},
	"POST /api/v1/auth/register/merchant": {limits: limited("register-ip")},
	"POST /api/v1/auth/login":             {limits: limited("login-ip", "login-email")},
	"POST /api/v1/auth/refresh":           {limits: limited("refresh-ip")},
	"POST /api/v1/auth/logout":            {limits: limited("logout-ip")},
	"GET /api/v1/me":                      {roles: allRoles, limits: limited("user-read")},
	"GET /api/v1/wallet":                  {roles: []domain.Role{domain.RoleUser}, limits: limited("user-read")},
	"GET /api/v1/wallet/transactions":     {roles: []domain.Role{domain.RoleUser}, limits: limited("user-read")},
	"GET /api/docs/*any":                  {limits: exemptLimit("halaman dokumentasi statis, hanya ada bila ENABLE_API_DOCS=true")},
	"POST /api/v1/wallet/transfer": {
		roles:       []domain.Role{domain.RoleUser},
		limits:      limited("transfer-user"),
		idempotency: "wallet-transfer",
	},
	"POST /api/v1/wallet/topup/simulated": {
		roles:       []domain.Role{domain.RoleUser},
		limits:      limited("topup-simulated-user"),
		idempotency: "wallet-topup-simulated",
	},
	// Tanpa idempotency: top-up Midtrans tidak memindahkan saldo (lihat router.go).
	"POST /api/v1/wallet/topup": {roles: []domain.Role{domain.RoleUser}, limits: limited("topup-user")},
	// Halaman status memanggilnya berulang (polling); bacaan ringan, berbagi jatah dengan /wallet.
	"GET /api/v1/wallet/topups/:id": {roles: []domain.Role{domain.RoleUser}, limits: limited("user-read")},
	// Publik: dipanggil server Midtrans, keasliannya dijaga signature.
	// Tanpa idempotency: rotasi tidak memindahkan uang (lihat router.go).
	"POST /api/v1/merchant/api-key/rotate": {roles: merchantOnly, limits: limited("api-key-rotate-user")},
	"GET /api/v1/merchant/profile":         {roles: merchantOnly, limits: limited("user-read")},
	// Tanpa idempotency: ubah callback tidak memindahkan uang (lihat router.go).
	"PATCH /api/v1/merchant/callback-url": {roles: merchantOnly, limits: limited("merchant-settings-user")},
	"GET /api/v1/merchant/webhook-secret": {roles: merchantOnly, limits: limited("merchant-settings-user")},
	"POST /api/v1/webhooks/midtrans":      {limits: exemptLimit("server Midtrans dari IP yang berganti-ganti; retry-nya tidak boleh ditolak 429, keaslian dijaga signature")},
	// Dua pintu create payment request: rule dan endpoint sama, supaya jatah dan catatan
	// idempotency dipakai bersama.
	"POST /api/v1/payments": {
		roles:       merchantOnly,
		apiKey:      true,
		limits:      limited("payment-create-user"),
		idempotency: "payment-create",
	},
	"GET /api/v1/merchant/payments": {roles: merchantOnly, limits: limited("user-read")},
	"POST /api/v1/merchant/payments": {
		roles:       merchantOnly,
		limits:      limited("payment-create-user"),
		idempotency: "payment-create",
	},
	// Halaman bayar: hanya membaca, jadi berbagi jatah bacaan user.
	"GET /api/v1/payments/:id": {roles: []domain.Role{domain.RoleUser}, limits: limited("user-read")},
	"POST /api/v1/payments/:id/pay": {
		roles:       []domain.Role{domain.RoleUser},
		limits:      limited("checkout-user"),
		idempotency: "payment-checkout",
	},
	// Dua pintu refund: rule dan endpoint sama, seperti create payment.
	"POST /api/v1/payments/:id/refund": {
		roles:       merchantOnly,
		apiKey:      true,
		limits:      limited("refund-create-user"),
		idempotency: "refund-create",
	},
	"POST /api/v1/merchant/payments/:id/refund": {
		roles:       merchantOnly,
		limits:      limited("refund-create-user"),
		idempotency: "refund-create",
	},
	"GET /api/v1/merchant/refunds": {roles: merchantOnly, limits: limited("user-read")},

	"GET /api/v1/admin/users":               {roles: adminOnly, limits: limited("user-read")},
	"PATCH /api/v1/admin/users/:id/status":  {roles: adminOnly, limits: limited("admin-write-user")},
	"GET /api/v1/admin/transactions":        {roles: adminOnly, limits: limited("user-read")},
	"GET /api/v1/admin/webhooks":            {roles: adminOnly, limits: limited("user-read")},
	"POST /api/v1/admin/webhooks/:id/retry": {roles: adminOnly, limits: limited("admin-write-user")},
}

// testAPIKey adalah satu-satunya API key yang dikenal fakeAPIKeys.
const testAPIKey = "pws_sk_policy-test-key"

// fakeAPIKeys mengenal testAPIKey sebagai merchant akun acak; key lain tidak dikenal.
type fakeAPIKeys struct{}

func (fakeAPIKeys) GetMerchantByAPIKeyHash(_ context.Context, hash string) (domain.Merchant, error) {
	if hash != credential.HashAPIKey(testAPIKey) {
		return domain.Merchant{}, domain.ErrMerchantNotFound
	}
	return domain.Merchant{ID: uuid.New(), UserID: uuid.New()}, nil
}

// credentialFor membuat header Authorization yang sah untuk route p: API key untuk route Payment
// API, access token role pertama untuk route login lain, kosong untuk route public.
func credentialFor(t *testing.T, tokens *token.Manager, p policy) string {
	t.Helper()
	switch {
	case p.apiKey:
		return "Bearer " + testAPIKey
	case len(p.roles) > 0:
		return newBearer(t, tokens, p.roles[0])
	default:
		return ""
	}
}

// TestRoutePolicy_APIKeyRoutesAreMerchantOnly: APIKeyAuth selalu memasang role merchant, jadi
// route Payment API yang mencatat role lain berarti policy-nya salah tulis.
func TestRoutePolicy_APIKeyRoutesAreMerchantOnly(t *testing.T) {
	for key, p := range routePolicy {
		if p.apiKey && !slices.Equal(p.roles, merchantOnly) {
			t.Errorf("%s uses API key auth, so roles must be merchantOnly, got %v", key, p.roles)
		}
	}
}

func TestRoutePolicy_CoversEveryRoute(t *testing.T) {
	router := newPolicyRouter(t, newTestTokens(t), allowAll{})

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

func TestRoutePolicy_DeclaresLimits(t *testing.T) {
	for key, p := range routePolicy {
		hasRules := len(p.limits.rules) > 0
		hasReason := p.limits.exemptReason != ""
		if hasRules == hasReason {
			t.Errorf("%s: limits must use either limited(...) or exemptLimit(reason)", key)
		}
	}
}

// TestRoutePolicy_LimitsEnforced membuktikan setiap route memeriksa tepat rule yang tercatat,
// dengan urutan yang sama, dan route ber-login baru dihitung setelah lolos Auth.
func TestRoutePolicy_LimitsEnforced(t *testing.T) {
	tokens := newTestTokens(t)

	for key, p := range routePolicy {
		method, path, _ := strings.Cut(key, " ")
		path = concretePath(path)

		t.Run(key, func(t *testing.T) {
			limiter := &recordingLimiter{}
			router := newPolicyRouter(t, tokens, limiter)

			authorization := credentialFor(t, tokens, p)
			// Body berisi email supaya rule per email ikut diperiksa.
			request := httptest.NewRequest(method, path, strings.NewReader(`{"email":"user@example.com"}`))
			if authorization != "" {
				request.Header.Set("Authorization", authorization)
			}
			router.ServeHTTP(httptest.NewRecorder(), request)

			if !slices.Equal(limiter.rules, p.limits.rules) {
				t.Errorf("checked rules %v, want %v", limiter.rules, p.limits.rules)
			}
		})

		if len(p.roles) == 0 {
			continue
		}
		t.Run(key+" without token", func(t *testing.T) {
			limiter := &recordingLimiter{}
			router := newPolicyRouter(t, tokens, limiter)
			serveWithToken(router, method, path, "")
			if len(limiter.rules) != 0 {
				t.Errorf("rejected request checked rules %v; rate limit must run after Auth", limiter.rules)
			}
		})
	}
}

// recordingLimiter mencatat nama rule yang diperiksa, lalu selalu mengizinkan.
type recordingLimiter struct {
	rules []string
}

func (r *recordingLimiter) Allow(_ context.Context, rule ratelimit.Rule, _ string) (ratelimit.Result, error) {
	r.rules = append(r.rules, rule.Name)
	return ratelimit.Result{Allowed: true}, nil
}

func TestRoutePolicy_Enforced(t *testing.T) {
	tokens := newTestTokens(t)
	router := newPolicyRouter(t, tokens, allowAll{})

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
		// Setiap route ber-login hanya menerima kredensialnya sendiri: route Payment API menolak
		// access token JWT, dan route dashboard menolak API key.
		t.Run(key+" with the other credential", func(t *testing.T) {
			other := "Bearer " + testAPIKey
			if p.apiKey {
				other = newBearer(t, tokens, domain.RoleMerchant)
			}
			recorder := serveWithToken(router, method, path, other)
			if code := errorCode(t, recorder); recorder.Code != http.StatusUnauthorized || code != apierror.CodeUnauthorized {
				t.Errorf("status %d, code %q; want %d %q", recorder.Code, code, http.StatusUnauthorized, apierror.CodeUnauthorized)
			}
		})
		if p.apiKey {
			t.Run(key+" with API key", func(t *testing.T) {
				recorder := serveWithToken(router, method, path, credentialFor(t, tokens, p))
				if code := errorCode(t, recorder); isGuardCode(code) {
					t.Errorf("valid API key rejected: status %d, code %q", recorder.Code, code)
				}
			})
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

// TestRoutePolicy_IdempotencyEnforced membuktikan setiap route memakai Idempotency dengan nama
// endpoint yang tercatat (atau tidak memakainya sama sekali), dan baru setelah Auth dan rate
// limit: request yang ditolak lebih dulu tidak boleh membuat catatan di store.
func TestRoutePolicy_IdempotencyEnforced(t *testing.T) {
	tokens := newTestTokens(t)

	for key, p := range routePolicy {
		method, path, _ := strings.Cut(key, " ")
		path = concretePath(path)

		t.Run(key, func(t *testing.T) {
			authorization := credentialFor(t, tokens, p)
			store := &recordingStore{}
			serveIdempotent(newPolicyRouterWith(t, tokens, allowAll{}, store), method, path, authorization)

			var want []string
			if p.idempotency != "" {
				want = []string{p.idempotency}
			}
			if !slices.Equal(store.endpoints, want) {
				t.Errorf("idempotency endpoints %v, want %v", store.endpoints, want)
			}
		})

		if p.idempotency == "" {
			continue
		}
		t.Run(key+" rate limited", func(t *testing.T) {
			authorization := credentialFor(t, tokens, p)
			store := &recordingStore{}
			serveIdempotent(newPolicyRouterWith(t, tokens, denyAll{}, store), method, path, authorization)
			if len(store.endpoints) != 0 {
				t.Errorf("rate-limited request reached the store %v; Idempotency must run after rate limit", store.endpoints)
			}
		})
		if len(p.roles) == 0 {
			continue
		}
		t.Run(key+" without token", func(t *testing.T) {
			store := &recordingStore{}
			serveIdempotent(newPolicyRouterWith(t, tokens, allowAll{}, store), method, path, "")
			if len(store.endpoints) != 0 {
				t.Errorf("rejected request reached the store %v; Idempotency must run after Auth", store.endpoints)
			}
		})
	}
}

// serveIdempotent mengirim request dengan Idempotency-Key, supaya middleware sampai membuka store.
func serveIdempotent(router *gin.Engine, method, path, authorization string) {
	request := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	request.Header.Set("Idempotency-Key", "policy-test")
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	router.ServeHTTP(httptest.NewRecorder(), request)
}

// recordingStore mencatat nama endpoint setiap Begin, lalu menganggap request itu baru.
type recordingStore struct {
	alwaysStart
	endpoints []string
}

func (s *recordingStore) Begin(ctx context.Context, key idempotency.Key, hash string) (idempotency.Outcome, error) {
	s.endpoints = append(s.endpoints, key.Endpoint)
	return s.alwaysStart.Begin(ctx, key, hash)
}

// denyAll menolak semua request, seperti jatah yang sudah habis.
type denyAll struct{}

func (denyAll) Allow(context.Context, ratelimit.Rule, string) (ratelimit.Result, error) {
	return ratelimit.Result{Allowed: false, RetryAfter: time.Second}, nil
}

// newPolicyRouter merakit router asli dengan fake service: yang diuji hanya penjaga route,
// rate limit, dan idempotency-nya, jadi hasil handler di belakangnya tidak penting. Semua fitur
// opsional dinyalakan (EnableAPIDocs, EnableSimulatedTopup, Topup), supaya route-nya juga wajib
// tercatat di routePolicy.
func newPolicyRouter(t *testing.T, tokens *token.Manager, limiter middleware.Limiter) *gin.Engine {
	t.Helper()
	return newPolicyRouterWith(t, tokens, limiter, alwaysStart{})
}

func newPolicyRouterWith(t *testing.T, tokens *token.Manager, limiter middleware.Limiter, store middleware.IdempotencyStore) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router, err := NewRouter(zap.NewNop(), Dependencies{
		Auth:                 &fakeAuthService{},
		Wallet:               &fakeWalletService{},
		Merchant:             &fakeMerchantService{},
		Payment:              &fakePaymentService{},
		Refund:               &fakeRefundService{},
		Admin:                &fakeAdminService{},
		AccessTokens:         tokens,
		APIKeys:              fakeAPIKeys{},
		RateLimiter:          limiter,
		Idempotency:          store,
		EnableAPIDocs:        true,
		EnableSimulatedTopup: true,
		Topup:                &fakeTopupService{},
	})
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

// concretePath mengganti parameter path supaya route-nya bisa dipanggil: ":id" menjadi UUID,
// wildcard "*file" menjadi "index.html".
func concretePath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		switch {
		case strings.HasPrefix(segment, ":"):
			segments[i] = uuid.NewString()
		case strings.HasPrefix(segment, "*"):
			segments[i] = "index.html"
		}
	}
	return strings.Join(segments, "/")
}

// errorCode membaca error.code dari body; string kosong bila response bukan error.
// Response non-JSON (mis. halaman HTML Swagger UI) juga bukan error API, karena penjaga
// dan handler selalu menulis error sebagai JSON.
func errorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
		return ""
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not valid JSON: %s", recorder.Body.String())
	}
	return body.Error.Code
}

// isGuardCode melaporkan apakah response ditulis oleh middleware Auth atau RequireRole.
func isGuardCode(code string) bool {
	return code == apierror.CodeUnauthorized || code == apierror.CodeForbidden
}
