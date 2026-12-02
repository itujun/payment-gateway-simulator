//go:build integration

package httphandler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/password"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
)

const adminUsersFlowPath = "/api/v1/admin/users"

type flowAccount struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	IsActive bool   `json:"is_active"`
	Wallet   *struct {
		ID      string `json:"id"`
		Balance string `json:"balance"`
	} `json:"wallet"`
	Merchant *struct {
		BusinessName string `json:"business_name"`
		Balance      string `json:"balance"`
	} `json:"merchant"`
}

type flowAccountPage struct {
	Data       []flowAccount `json:"data"`
	NextCursor *string       `json:"next_cursor"`
}

// adminSession membuat akun admin lewat AdminRegistrar, jalur yang sama dengan cmd/admin, lalu
// login lewat API seperti akun lain.
func (f authFlow) adminSession(email string) loginSession {
	f.t.Helper()
	registrar := auth.NewAdminRegistrar(postgres.NewUserRepository(f.pool), password.Hasher{})
	if _, err := registrar.Register(f.t.Context(), email, flowPassword); err != nil {
		f.t.Fatalf("register admin: %v", err)
	}
	return f.login(email)
}

// accounts memanggil daftar akun dan mewajibkan 200 + no-store.
func (f authFlow) accounts(accessToken string, query url.Values, step string) flowAccountPage {
	f.t.Helper()
	path := adminUsersFlowPath
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	rec := f.send(call{method: http.MethodGet, path: path, accessToken: accessToken})
	f.expect(rec, http.StatusOK, step)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Errorf("%s: Cache-Control = %q, want no-store", step, got)
	}
	return decode[flowAccountPage](f.t, rec)
}

func accountEmails(page flowAccountPage) []string {
	var out []string
	for _, a := range page.Data {
		out = append(out, a.Email)
	}
	return out
}

func TestAdminUsersFlow(t *testing.T) {
	flow := newAuthFlow(t)
	admin := flow.adminSession("admin@paywaysim.id")
	budi := flow.party("budi@example.com")
	flow.setBalance(budi, "1500.50")
	flow.merchant("toko@example.com")
	sari := flow.party("sari@example.com")
	flow.setActive(sari.userID, false)

	// 1. Semua akun, terbaru lebih dulu, termasuk akun nonaktif dan admin sendiri.
	all := flow.accounts(admin.access, nil, "1. all accounts")
	want := []string{"sari@example.com", "toko@example.com", "budi@example.com", "admin@paywaysim.id"}
	if got := accountEmails(all); !slices.Equal(got, want) || all.NextCursor != nil {
		t.Fatalf("1. accounts = %v (next %v), want %v on one page", got, all.NextCursor, want)
	}
	sariRow, toko, budiRow, adminRow := all.Data[0], all.Data[1], all.Data[2], all.Data[3]
	if sariRow.IsActive || sariRow.Role != "user" {
		t.Errorf("1. sari = %+v, want an inactive user", sariRow)
	}
	if toko.Role != "merchant" || toko.Wallet != nil || toko.Merchant == nil ||
		toko.Merchant.BusinessName != "TokoKopi" || toko.Merchant.Balance != "0.00" {
		t.Errorf("1. toko = %+v (merchant %+v), want merchant TokoKopi with 0.00 and no wallet", toko, toko.Merchant)
	}
	if budiRow.ID != budi.userID || budiRow.Merchant != nil || budiRow.Wallet == nil ||
		budiRow.Wallet.ID != budi.walletID || budiRow.Wallet.Balance != "1500.50" {
		t.Errorf("1. budi = %+v (wallet %+v), want wallet %s with 1500.50", budiRow, budiRow.Wallet, budi.walletID)
	}
	if adminRow.Role != "admin" || !adminRow.IsActive || adminRow.Wallet != nil || adminRow.Merchant != nil {
		t.Errorf("1. admin = %+v, want an active admin without wallet and merchant", adminRow)
	}

	// 2. Filter role dan potongan email (tidak peka huruf besar-kecil).
	if got := accountEmails(flow.accounts(admin.access, url.Values{"role": {"merchant"}}, "2. role")); !slices.Equal(got, []string{"toko@example.com"}) {
		t.Errorf("2. role=merchant = %v, want only toko", got)
	}
	if got := accountEmails(flow.accounts(admin.access, url.Values{"q": {" BUDI "}}, "2. q")); !slices.Equal(got, []string{"budi@example.com"}) {
		t.Errorf("2. q=BUDI = %v, want only budi", got)
	}

	// 3. Dua halaman berukuran 2 lewat next_cursor, tanpa akun terlewat atau ganda.
	first := flow.accounts(admin.access, url.Values{"limit": {"2"}}, "3. page 1")
	if first.NextCursor == nil {
		t.Fatal("3. page 1 has no next_cursor")
	}
	second := flow.accounts(admin.access, url.Values{"limit": {"2"}, "cursor": {*first.NextCursor}}, "3. page 2")
	if got := slices.Concat(accountEmails(first), accountEmails(second)); !slices.Equal(got, want) || second.NextCursor != nil {
		t.Errorf("3. paged = %v (next %v), want %v and a last page", got, second.NextCursor, want)
	}
}

func TestAdminUsersFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	admin := flow.adminSession("admin@paywaysim.id")
	budi := flow.party("budi@example.com")
	toko := flow.merchant("toko@example.com")

	// Admin bukan role lain, dan role lain bukan admin.
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminUsersFlowPath}), http.StatusUnauthorized, "UNAUTHORIZED", "no token")
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminUsersFlowPath, accessToken: budi.access}),
		http.StatusForbidden, "FORBIDDEN", "user token")
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminUsersFlowPath, accessToken: toko.access}),
		http.StatusForbidden, "FORBIDDEN", "merchant token")
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: "/api/v1/wallet", accessToken: admin.access}),
		http.StatusForbidden, "FORBIDDEN", "admin at a user route")

	for name, query := range map[string]url.Values{
		"unknown role": {"role": {"owner"}},
		"limit zero":   {"limit": {"0"}},
		"bad cursor":   {"cursor": {"bukan-cursor"}},
	} {
		rec := flow.send(call{method: http.MethodGet, path: adminUsersFlowPath + "?" + query.Encode(), accessToken: admin.access})
		flow.expectRejected(rec, http.StatusBadRequest, "VALIDATION_ERROR", name)
	}

	// Token admin masih berlaku 15 menit, tetapi akunnya dibaca ulang di setiap request.
	flow.setActive(admin.user.ID, false)
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: adminUsersFlowPath, accessToken: admin.access}),
		http.StatusForbidden, "ACCOUNT_DISABLED", "disabled admin")
}

func (f authFlow) setStatus(accessToken, userID string, active bool) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.send(call{method: http.MethodPatch, path: adminUsersFlowPath + "/" + userID + "/status",
		body: map[string]bool{"is_active": active}, accessToken: accessToken})
}

func TestAdminAccountStatusFlow(t *testing.T) {
	flow := newAuthFlow(t)
	admin := flow.adminSession("admin@paywaysim.id")
	budiUser := flow.register("budi@example.com")
	budi := flow.login("budi@example.com")
	tokoKey := flow.registerMerchant("toko@example.com")
	toko := flow.login("toko@example.com")
	paymentAPI := flow.paymentAPI()

	// 1. Admin menonaktifkan Budi: response berisi status baru, semua sesi Budi dicabut.
	rec := flow.setStatus(admin.access, budiUser.ID, false)
	flow.expect(rec, http.StatusOK, "1. deactivate budi")
	if got := decode[flowAccount](t, rec); got.ID != budiUser.ID || got.IsActive || got.Role != "user" {
		t.Errorf("1. response = %+v, want budi inactive", got)
	}
	flow.expectActiveTokens(budiUser.ID, 0)

	// 2. Budi tidak bisa refresh, login, maupun membaca wallet dengan access token lama.
	flow.expectRejected(flow.send(call{method: http.MethodPost, path: "/api/v1/auth/refresh", refreshToken: budi.refresh}),
		http.StatusUnauthorized, "INVALID_REFRESH_TOKEN", "2. refresh")
	flow.expectRejected(flow.send(call{method: http.MethodPost, path: "/api/v1/auth/login",
		body: map[string]string{"email": "budi@example.com", "password": flowPassword}}),
		http.StatusForbidden, "ACCOUNT_DISABLED", "2. login")
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: "/api/v1/wallet", accessToken: budi.access}),
		http.StatusForbidden, "ACCOUNT_DISABLED", "2. wallet with old access token")

	// 3. Merchant yang dinonaktifkan: API key ditolak di setiap request, dashboard juga.
	flow.expectAPIKey(paymentAPI, tokoKey, http.StatusOK, "3. api key before")
	flow.expect(flow.setStatus(admin.access, toko.user.ID, false), http.StatusOK, "3. deactivate toko")
	flow.expectAPIKey(paymentAPI, tokoKey, http.StatusForbidden, "3. api key after")
	flow.expectRejected(flow.send(call{method: http.MethodGet, path: "/api/v1/merchant/profile", accessToken: toko.access}),
		http.StatusForbidden, "ACCOUNT_DISABLED", "3. dashboard")

	// 4. Daftar akun admin menunjukkan keduanya nonaktif.
	for _, a := range flow.accounts(admin.access, nil, "4. list").Data {
		if a.Role != "admin" && a.IsActive {
			t.Errorf("4. %s is still active", a.Email)
		}
	}

	// 5. Diaktifkan lagi: Budi bisa login, tetapi sesi lama tetap mati.
	flow.expect(flow.setStatus(admin.access, budiUser.ID, true), http.StatusOK, "5. activate budi")
	again := flow.login("budi@example.com")
	flow.me(again.access)
	flow.expectRejected(flow.send(call{method: http.MethodPost, path: "/api/v1/auth/refresh", refreshToken: budi.refresh}),
		http.StatusUnauthorized, "INVALID_REFRESH_TOKEN", "5. old refresh token")
}

func TestAdminAccountStatusFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	admin := flow.adminSession("admin@paywaysim.id")
	other := flow.adminSession("admin2@paywaysim.id")
	budi := flow.party("budi@example.com")

	// Akun admin terlindungi, termasuk milik sendiri: admin tidak bisa mengunci dirinya keluar.
	flow.expectRejected(flow.setStatus(admin.access, admin.user.ID, false),
		http.StatusUnprocessableEntity, "ADMIN_ACCOUNT_PROTECTED", "self")
	flow.expectRejected(flow.setStatus(admin.access, other.user.ID, false),
		http.StatusUnprocessableEntity, "ADMIN_ACCOUNT_PROTECTED", "other admin")
	flow.me(other.access)

	flow.expectRejected(flow.setStatus(admin.access, "019a0000-0000-7000-8000-000000000000", false),
		http.StatusNotFound, "USER_NOT_FOUND", "unknown id")
	flow.expectRejected(flow.setStatus(budi.access, budi.userID, false), http.StatusForbidden, "FORBIDDEN", "user token")
	flow.expectRejected(flow.setStatus("", budi.userID, false), http.StatusUnauthorized, "UNAUTHORIZED", "no token")

	// Admin yang sudah dinonaktifkan (lewat database) tidak bisa lagi mengubah akun lain.
	flow.setActive(admin.user.ID, false)
	flow.expectRejected(flow.setStatus(admin.access, budi.userID, false), http.StatusForbidden, "ACCOUNT_DISABLED", "disabled admin")
	// /me menjawab 403 untuk akun nonaktif, jadi 200 di sini berarti Budi masih aktif.
	flow.me(budi.access)
}
