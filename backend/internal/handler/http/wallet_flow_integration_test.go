//go:build integration

package httphandler

import (
	"net/http"
	"testing"
)

// flowWallet dibaca lewat struct lokal, bukan walletResponse, supaya nama field yang berubah ketahuan.
type flowWallet struct {
	ID       string `json:"id"`
	Balance  string `json:"balance"`
	Currency string `json:"currency"`
}

func TestWalletFlow(t *testing.T) {
	flow := newAuthFlow(t)
	user := flow.register("budi@example.com")
	session := flow.login("budi@example.com")

	// 1. User baru langsung punya wallet bersaldo nol.
	if got := flow.wallet(session.access); got.Balance != "0.00" || got.Currency != "IDR" || got.ID == "" {
		t.Errorf("new wallet = %+v, want balance 0.00 IDR", got)
	}

	// 2. Saldo bersen dari database sampai ke JSON tanpa pembulatan.
	if _, err := flow.pool.Exec(t.Context(), "UPDATE wallets SET balance = 150000.50 WHERE user_id = $1", user.ID); err != nil {
		t.Fatalf("set balance: %v", err)
	}
	if got := flow.wallet(session.access); got.Balance != "150000.50" {
		t.Errorf("balance = %q, want 150000.50", got.Balance)
	}

	// 3. Akun dinonaktifkan: tiket masih berlaku, tapi saldo dibaca bersama status akun dan ditolak.
	if _, err := flow.pool.Exec(t.Context(), "UPDATE users SET is_active = false WHERE id = $1", user.ID); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	rec := flow.send(call{method: http.MethodGet, path: "/api/v1/wallet", accessToken: session.access})
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "disabled wallet")
}

// Merchant tidak punya wallet; ditolak satpam lantai (RequireRole) sebelum handler berjalan.
func TestWalletFlow_MerchantForbidden(t *testing.T) {
	flow := newAuthFlow(t)
	rec := flow.send(call{method: http.MethodPost, path: "/api/v1/auth/register/merchant", body: map[string]string{
		"email": "toko@example.com", "password": flowPassword, "business_name": "TokoKopi",
	}})
	flow.expect(rec, http.StatusCreated, "register merchant")
	session := flow.login("toko@example.com")

	rec = flow.send(call{method: http.MethodGet, path: "/api/v1/wallet", accessToken: session.access})
	flow.expectRejected(rec, http.StatusForbidden, "FORBIDDEN", "merchant wallet")
}

// wallet memanggil GET /wallet dan mewajibkan 200.
func (f authFlow) wallet(accessToken string) flowWallet {
	f.t.Helper()
	rec := f.send(call{method: http.MethodGet, path: "/api/v1/wallet", accessToken: accessToken})
	f.expect(rec, http.StatusOK, "/wallet")
	return decode[flowWallet](f.t, rec)
}
