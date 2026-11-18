package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/token"
)

func TestLogout_RevokesTokenHash(t *testing.T) {
	deps := newTestDeps()
	service := deps.service()

	if err := service.Logout(context.Background(), "pws_rt_old"); err != nil {
		t.Fatalf("Logout: %v", err)
	}

	// Yang dicabut di database adalah hash token, bukan nilai aslinya.
	stored := deps.refreshTokens
	if stored.calls != 1 || stored.tokenHash != token.HashRefreshToken("pws_rt_old") {
		t.Errorf("revoked %d time(s) with hash %q, want once with the hash of the token", stored.calls, stored.tokenHash)
	}
}

// Error database diteruskan, supaya handler menjawab 500 dan cookie tidak dihapus.
func TestLogout_DatabaseFails(t *testing.T) {
	errBoom := errors.New("boom")
	deps := newTestDeps()
	deps.refreshTokens.err = errBoom
	service := deps.service()

	if err := service.Logout(context.Background(), "pws_rt_old"); !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want %v", err, errBoom)
	}
}
