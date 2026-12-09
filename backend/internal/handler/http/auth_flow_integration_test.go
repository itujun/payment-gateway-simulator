//go:build integration

package httphandler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/credential"
	"github.com/itujun/payment-gateway-simulator/backend/internal/idempotency"
	"github.com/itujun/payment-gateway-simulator/backend/internal/middleware"
	"github.com/itujun/payment-gateway-simulator/backend/internal/password"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testredis"
	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/admin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/callbackurl"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/merchant"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/payment"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/refund"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/wallet"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Test di file ini menjalankan alur auth dari request HTTP sampai PostgreSQL asli, melewati
// router, middleware, handler, usecase, dan repository yang sama dengan main.go. Unit test
// tiap lapisan memakai fake; di sini yang diuji adalah sambungan antar lapisan.
//
// Bentuk JSON dibaca lewat struct lokal (bukan DTO handler) dan kode error ditulis sebagai teks,
// supaya nama field atau kode yang berubah ketahuan, bukan ikut berubah bersama kodenya.

const flowPassword = "rahasia123"

func TestAuthFlow(t *testing.T) {
	flow := newAuthFlow(t)

	// 1. Register: email dirapikan, role tidak bisa dipilih lewat body, waktu dalam UTC.
	rec := flow.send(call{method: http.MethodPost, path: "/api/v1/auth/register", body: map[string]string{
		"email": "  Budi@Example.COM ", "password": flowPassword, "role": "admin",
	}})
	flow.expect(rec, http.StatusCreated, "register")
	registered := decode[flowUser](t, rec)
	if registered.Email != "budi@example.com" || registered.Role != "user" {
		t.Errorf("registered = %+v, want budi@example.com with role user", registered)
	}
	if !strings.HasSuffix(registered.CreatedAt, "Z") {
		t.Errorf("created_at = %q, want UTC (suffix Z)", registered.CreatedAt)
	}

	// 2. Login dengan huruf besar tetap masuk ke akun yang sama.
	first := flow.login("BUDI@example.com")
	if first.user.ID != registered.ID {
		t.Fatalf("login user id = %s, want %s", first.user.ID, registered.ID)
	}

	// 3. Access token membuka /me.
	if me := flow.me(first.access); me.ID != registered.ID {
		t.Errorf("/me id = %s, want %s", me.ID, registered.ID)
	}

	// 4. Refresh menukar kupon A dengan B; access token baru juga berlaku.
	rec = flow.send(call{method: http.MethodPost, path: "/api/v1/auth/refresh", refreshToken: first.refresh})
	flow.expect(rec, http.StatusOK, "refresh A")
	second := sessionFrom(t, rec)
	if second.refresh == first.refresh {
		t.Fatal("refresh returned the same refresh token, want a rotated one")
	}
	flow.me(second.access)

	// 5. Kupon A dipakai lagi (fotokopi): ditolak dan cookie dikosongkan.
	rec = flow.send(call{method: http.MethodPost, path: "/api/v1/auth/refresh", refreshToken: first.refresh})
	flow.expectRejected(rec, http.StatusUnauthorized, "INVALID_REFRESH_TOKEN", "reuse A")
	expectClearedCookie(t, rec, "reuse A")

	// 6. Reuse detection mencabut semua kupon user, termasuk B milik pemilik sah.
	rec = flow.send(call{method: http.MethodPost, path: "/api/v1/auth/refresh", refreshToken: second.refresh})
	flow.expectRejected(rec, http.StatusUnauthorized, "INVALID_REFRESH_TOKEN", "refresh B after reuse")
	flow.expectActiveTokens(registered.ID, 0)

	// 7. Login baru lalu logout: kupon dicabut dan cookie dikosongkan.
	third := flow.login("budi@example.com")
	rec = flow.send(call{method: http.MethodPost, path: "/api/v1/auth/logout", refreshToken: third.refresh})
	flow.expect(rec, http.StatusNoContent, "logout")
	expectClearedCookie(t, rec, "logout")
	flow.expectActiveTokens(registered.ID, 0)

	rec = flow.send(call{method: http.MethodPost, path: "/api/v1/auth/refresh", refreshToken: third.refresh})
	flow.expectRejected(rec, http.StatusUnauthorized, "INVALID_REFRESH_TOKEN", "refresh after logout")

	// 8. Access token tidak bisa dicabut: setelah logout tetap berlaku sampai habis (maks. 15 menit).
	// Karena itu frontend wajib membuangnya dari memori saat logout.
	flow.me(third.access)
}

func TestAuthFlow_DisabledAccount(t *testing.T) {
	flow := newAuthFlow(t)
	user := flow.register("budi@example.com")
	session := flow.login("budi@example.com")

	if _, err := flow.pool.Exec(t.Context(), "UPDATE users SET is_active = false WHERE id = $1", user.ID); err != nil {
		t.Fatalf("disable user: %v", err)
	}

	// Tiket masih berlaku (satpam tidak membaca DB), tapi /me membaca DB dan menolak.
	rec := flow.send(call{method: http.MethodGet, path: "/api/v1/me", accessToken: session.access})
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "/me")

	rec = flow.send(call{method: http.MethodPost, path: "/api/v1/auth/refresh", refreshToken: session.refresh})
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "refresh")
	expectClearedCookie(t, rec, "refresh")

	rec = flow.send(call{method: http.MethodPost, path: "/api/v1/auth/login", body: map[string]string{
		"email": "budi@example.com", "password": flowPassword,
	}})
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "login")

	// Refresh mencabut kupon lama tanpa pengganti, dan login yang ditolak tidak membuat kupon.
	flow.expectActiveTokens(user.ID, 0)
}

func TestAuthFlow_Merchant(t *testing.T) {
	flow := newAuthFlow(t)

	rec := flow.send(call{method: http.MethodPost, path: "/api/v1/auth/register/merchant", body: map[string]string{
		"email": "toko@example.com", "password": flowPassword, "business_name": "  TokoKopi ",
	}})
	flow.expect(rec, http.StatusCreated, "register merchant")
	var registered struct {
		User     flowUser `json:"user"`
		Merchant struct {
			ID           string `json:"id"`
			BusinessName string `json:"business_name"`
			APIKeyPrefix string `json:"api_key_prefix"`
		} `json:"merchant"`
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &registered); err != nil {
		t.Fatalf("decode register merchant: %v", err)
	}
	if registered.User.Role != "merchant" || registered.Merchant.BusinessName != "TokoKopi" {
		t.Errorf("registered = %+v, want role merchant and trimmed business name", registered)
	}
	if !strings.HasPrefix(registered.APIKey, registered.Merchant.APIKeyPrefix) {
		t.Errorf("api_key does not start with api_key_prefix %q", registered.Merchant.APIKeyPrefix)
	}

	// Yang tersimpan hanya hash dari API key di response, dan merchant tidak punya wallet.
	var storedHash string
	var wallets int
	err := flow.pool.QueryRow(t.Context(), `
		SELECT m.api_key_hash, (SELECT count(*) FROM wallets w WHERE w.user_id = m.user_id)
		FROM merchants m WHERE m.id = $1`, registered.Merchant.ID).Scan(&storedHash, &wallets)
	if err != nil {
		t.Fatalf("query merchant: %v", err)
	}
	if storedHash != credential.HashAPIKey(registered.APIKey) {
		t.Error("api_key_hash does not match the hash of the returned api_key")
	}
	if wallets != 0 {
		t.Errorf("wallets = %d, want 0 for a merchant", wallets)
	}

	// Merchant login dan /me lewat jalur yang sama dengan user.
	session := flow.login("toko@example.com")
	if me := flow.me(session.access); me.Role != "merchant" {
		t.Errorf("/me role = %q, want merchant", me.Role)
	}
}

// authFlow merakit lapisan yang sama dengan main.go (auth, wallet, payment, refund, dan store
// idempotency) di atas PostgreSQL testdb dan Redis testredis. Hanya rate limiter yang diganti
// allowAll: jatah per IP akan habis di tengah alur (test beban memasang limiter asli lewat
// withRateLimiter). Key Redis tiap test tidak bertabrakan karena berisi user ID yang acak.
type authFlow struct {
	t      *testing.T
	router http.Handler
	pool   *pgxpool.Pool
	// gateway menggantikan Midtrans: satu-satunya bagian luar yang tidak dijalankan asli.
	gateway *flowGateway
	// deps adalah rakitan router ini, dipakai ulang withRateLimiter.
	deps Dependencies
}

func newAuthFlow(t *testing.T) authFlow {
	t.Helper()
	pool := testdb.New(t)

	issuer := flowIssuer(t)
	tokens, err := token.NewManager(bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	users := postgres.NewUserRepository(pool)
	service := auth.NewService(
		users,
		postgres.NewRefreshTokenRepository(pool),
		password.Hasher{},
		issuer,
		tokens,
	)
	wallets := postgres.NewWalletRepository(pool)
	merchants := postgres.NewMerchantRepository(pool)
	gateway := &flowGateway{}
	deps := Dependencies{
		Auth:     service,
		Wallet:   wallet.NewService(wallets),
		Merchant: merchant.NewService(merchants, issuer, merchant.Config{Callback: callbackurl.Policy{RequireHTTPS: true}}),
		Payment: payment.NewService(merchants, postgres.NewPaymentRequestRepository(pool),
			payment.Config{Callback: callbackurl.Policy{RequireHTTPS: true}}),
		// Tanpa notifier: test alur tidak menjalankan worker webhook, event cukup dicek di outbox.
		Refund:       refund.NewService(merchants, postgres.NewRefundRepository(pool), nil),
		Admin:        admin.NewService(users, users, wallets, postgres.NewWebhookRepository(pool), nil),
		Topup:        wallet.NewTopupService(wallets, postgres.NewTopupRepository(pool), gateway),
		AccessTokens: tokens,
		APIKeys:      merchants,
		PublicAppURL: flowPublicAppURL,
		RateLimiter:  allowAll{},
		Idempotency:  idempotency.NewStore(testredis.Client(t)),
		// Sama dengan .env.example dan compose dev, supaya alur top-up simulasi bisa diuji.
		EnableSimulatedTopup: true,
	}
	router, err := NewRouter(zap.NewNop(), deps)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return authFlow{t: t, router: router, pool: pool, gateway: gateway, deps: deps}
}

// withRateLimiter merakit router kedua di atas PostgreSQL dan Redis yang sama, hanya dengan
// limiter lain. Data disiapkan lewat router allowAll, lalu beban dikirim lewat router ini.
func (f authFlow) withRateLimiter(limiter middleware.Limiter) authFlow {
	f.t.Helper()
	deps := f.deps
	deps.RateLimiter = limiter
	router, err := NewRouter(zap.NewNop(), deps)
	if err != nil {
		f.t.Fatalf("NewRouter: %v", err)
	}
	f.router, f.deps = router, deps
	return f
}

// flowIssuer adalah mesin kredensial test alur dengan kunci tetap: dipakai register (newAuthFlow),
// worker webhook, dan test yang membuka secret tersimpan, jadi semuanya cocok satu sama lain.
func flowIssuer(t *testing.T) *credential.Issuer {
	t.Helper()
	issuer, err := credential.NewIssuer(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}
	return issuer
}

// call adalah satu request. Field yang kosong tidak dikirim.
type call struct {
	method       string
	path         string
	body         any
	accessToken  string
	refreshToken string
}

func (f authFlow) send(c call) *httptest.ResponseRecorder {
	f.t.Helper()
	var body io.Reader
	if c.body != nil {
		raw, err := json.Marshal(c.body)
		if err != nil {
			f.t.Fatalf("encode body: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(c.method, c.path, body)
	if c.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.accessToken)
	}
	if c.refreshToken != "" {
		req.AddCookie(&http.Cookie{Name: refreshTokenCookieName, Value: c.refreshToken})
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// expect menghentikan test bila status salah: langkah berikutnya bergantung pada langkah ini.
func (f authFlow) expect(rec *httptest.ResponseRecorder, want int, step string) {
	f.t.Helper()
	if rec.Code != want {
		f.t.Fatalf("%s: status = %d, want %d; body: %s", step, rec.Code, want, rec.Body.String())
	}
}

// expectRejected memeriksa status dan error.code.
func (f authFlow) expectRejected(rec *httptest.ResponseRecorder, status int, code, step string) {
	f.t.Helper()
	f.expect(rec, status, step)
	if got := errorCode(f.t, rec); got != code {
		f.t.Errorf("%s: error.code = %q, want %q", step, got, code)
	}
}

func (f authFlow) register(email string) flowUser {
	f.t.Helper()
	rec := f.send(call{method: http.MethodPost, path: "/api/v1/auth/register", body: map[string]string{
		"email": email, "password": flowPassword,
	}})
	f.expect(rec, http.StatusCreated, "register")
	return decode[flowUser](f.t, rec)
}

func (f authFlow) login(email string) loginSession {
	f.t.Helper()
	rec := f.send(call{method: http.MethodPost, path: "/api/v1/auth/login", body: map[string]string{
		"email": email, "password": flowPassword,
	}})
	f.expect(rec, http.StatusOK, "login")
	return sessionFrom(f.t, rec)
}

// me memanggil /me dan mewajibkan 200.
func (f authFlow) me(accessToken string) flowUser {
	f.t.Helper()
	rec := f.send(call{method: http.MethodGet, path: "/api/v1/me", accessToken: accessToken})
	f.expect(rec, http.StatusOK, "/me")
	return decode[flowUser](f.t, rec)
}

// expectActiveTokens menghitung refresh token user yang belum dicabut dan belum kedaluwarsa.
func (f authFlow) expectActiveTokens(userID string, want int) {
	f.t.Helper()
	var got int
	err := f.pool.QueryRow(f.t.Context(),
		"SELECT count(*) FROM refresh_tokens WHERE user_id = $1 AND NOT revoked AND expires_at > now()",
		userID).Scan(&got)
	if err != nil {
		f.t.Fatalf("count refresh tokens: %v", err)
	}
	if got != want {
		f.t.Errorf("active refresh tokens = %d, want %d", got, want)
	}
}

type flowUser struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	CreatedAt string `json:"created_at"`
}

// loginSession adalah yang dipegang frontend setelah login atau refresh: access token di memori,
// refresh token di cookie.
type loginSession struct {
	access  string
	refresh string
	user    flowUser
}

func sessionFrom(t *testing.T, rec *httptest.ResponseRecorder) loginSession {
	t.Helper()
	body := decode[struct {
		AccessToken string   `json:"access_token"`
		TokenType   string   `json:"token_type"`
		User        flowUser `json:"user"`
	}](t, rec)
	if body.AccessToken == "" || body.TokenType != "Bearer" {
		t.Fatalf("token response = %s, want access_token with token_type Bearer", rec.Body.String())
	}
	cookie := refreshCookie(rec)
	if cookie == nil || cookie.Value == "" || !cookie.HttpOnly {
		t.Fatalf("Set-Cookie = %q, want HttpOnly %s cookie", rec.Header().Values("Set-Cookie"), refreshTokenCookieName)
	}
	if strings.Contains(rec.Body.String(), cookie.Value) {
		t.Fatal("refresh token leaked into the response body")
	}
	return loginSession{access: body.AccessToken, refresh: cookie.Value, user: body.User}
}

func refreshCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == refreshTokenCookieName {
			return c
		}
	}
	return nil
}

func expectClearedCookie(t *testing.T, rec *httptest.ResponseRecorder, step string) {
	t.Helper()
	if c := refreshCookie(rec); c == nil || c.Value != "" || c.MaxAge >= 0 {
		t.Errorf("%s: Set-Cookie = %q, want cleared %s cookie", step, rec.Header().Values("Set-Cookie"), refreshTokenCookieName)
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode response: %v; body: %s", err, rec.Body.String())
	}
	return v
}
