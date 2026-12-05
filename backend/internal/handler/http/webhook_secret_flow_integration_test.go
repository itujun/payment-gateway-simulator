//go:build integration

package httphandler

import (
	"net/http"
	"strings"
	"testing"
)

// Test di file ini membaca webhook secret lewat dashboard, dari request HTTP sampai PostgreSQL asli
// dan mesin kredensial yang sama dengan register. Yang dibuktikan: secret yang tampil adalah secret
// yang dipakai worker untuk menandatangani (isi kolom terenkripsi milik merchant itu), tetap sama
// di setiap pembacaan, dan hanya bisa dibaca pemiliknya lewat JWT.

func TestWebhookSecretFlow(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	warung := flow.merchant("warung@example.com")

	// 1. Secret TokoKopi = isi kolom terenkripsi miliknya setelah dibuka. Database tidak menyimpan
	//    teks aslinya.
	secret := flow.webhookSecret(toko, "1. read the secret")
	if !strings.HasPrefix(secret, "whsec_") {
		t.Errorf("1. secret = %q, want the whsec_ prefix", secret)
	}
	encrypted := flow.storedWebhookSecret(toko)
	if encrypted == secret || strings.Contains(encrypted, secret) {
		t.Errorf("1. stored secret %q contains the plaintext", encrypted)
	}
	opened, err := flowIssuer(t).DecryptWebhookSecret(encrypted)
	if err != nil || opened != secret {
		t.Errorf("1. stored secret opens to %q, %v; want the secret shown %q", opened, err, secret)
	}

	// 2. Dibaca lagi: secret sama (tidak dibuat baru setiap kali dibaca).
	if again := flow.webhookSecret(toko, "2. read again"); again != secret {
		t.Errorf("2. second read = %q, want the same secret %q", again, secret)
	}

	// 3. Setiap merchant punya secret sendiri.
	if other := flow.webhookSecret(warung, "3. another merchant"); other == secret {
		t.Errorf("3. two merchants share the secret %q", secret)
	}
}

func TestWebhookSecretFlow_Rejected(t *testing.T) {
	flow := newAuthFlow(t)
	toko := flow.merchant("toko@example.com")
	budi := flow.party("budi@example.com")

	// Hanya JWT merchant: API key yang bocor tidak ikut membuka secret, user biasa tidak punya secret.
	for _, tt := range []struct {
		name, credential string
		status           int
		code             string
	}{
		{"api key", toko.apiKey, http.StatusUnauthorized, "UNAUTHORIZED"},
		{"user token", budi.access, http.StatusForbidden, "FORBIDDEN"},
		{"no credential", "", http.StatusUnauthorized, "UNAUTHORIZED"},
	} {
		rec := flow.send(call{method: http.MethodGet, path: webhookSecretPath, accessToken: tt.credential})
		flow.expectRejected(rec, tt.status, tt.code, "webhook secret with "+tt.name)
	}

	// Akun dinonaktifkan setelah token terbit: dicek lagi di database.
	flow.setActive(toko.userID, false)
	rec := flow.send(call{method: http.MethodGet, path: webhookSecretPath, accessToken: toko.access})
	flow.expectRejected(rec, http.StatusForbidden, "ACCOUNT_DISABLED", "webhook secret of a disabled account")
}

// webhookSecret membaca GET /merchant/webhook-secret dan mewajibkan 200 + no-store.
func (f authFlow) webhookSecret(m flowMerchant, step string) string {
	f.t.Helper()
	rec := f.send(call{method: http.MethodGet, path: webhookSecretPath, accessToken: m.access})
	f.expect(rec, http.StatusOK, step)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		f.t.Errorf("%s: Cache-Control = %q, want no-store", step, got)
	}
	return decode[struct {
		WebhookSecret string `json:"webhook_secret"`
	}](f.t, rec).WebhookSecret
}

// storedWebhookSecret membaca kolom terenkripsi merchant m langsung dari database.
func (f authFlow) storedWebhookSecret(m flowMerchant) string {
	f.t.Helper()
	var encrypted string
	err := f.pool.QueryRow(f.t.Context(), "SELECT webhook_secret_encrypted FROM merchants WHERE user_id = $1", m.userID).
		Scan(&encrypted)
	if err != nil {
		f.t.Fatalf("read stored webhook secret: %v", err)
	}
	return encrypted
}
