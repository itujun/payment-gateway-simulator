package token

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// Panjang base64url tanpa padding dari 32 byte acak.
const tokenLength = 43

// Jam asli hampir selalu punya pecahan detik, padahal JWT menyimpan waktu dalam detik bulat.
// Pecahan 0,5 detik di sini memastikan pembulatan itu ikut diuji.
var testNow = time.Date(2026, 11, 15, 10, 0, 0, 500_000_000, time.UTC)

// newTestManager membuat Manager dengan jam yang bisa digeser lewat *clock.
func newTestManager(t *testing.T, fill byte, clock *time.Time) *Manager {
	t.Helper()
	m, err := NewManager(bytes.Repeat([]byte{fill}, SecretSize))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	m.now = func() time.Time { return *clock }
	return m
}

func TestNewManagerRejectsWrongSecretSize(t *testing.T) {
	for _, size := range []int{0, 16, 31, 33} {
		if _, err := NewManager(make([]byte, size)); err == nil {
			t.Errorf("NewManager with %d-byte secret: expected an error, got nil", size)
		}
	}
}

func TestAccessTokenRoundTrip(t *testing.T) {
	clock := testNow
	m := newTestManager(t, 1, &clock)
	userID := uuid.Must(uuid.NewV7())

	access, err := m.NewAccessToken(userID, domain.RoleMerchant)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}
	// ExpiresAt harus sama persis dengan exp di dalam token (dibulatkan ke bawah ke detik),
	// supaya client tidak mengira token masih berlaku padahal server sudah menolaknya.
	if want := testNow.Add(AccessTokenTTL).Truncate(time.Second); !access.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", access.ExpiresAt, want)
	}

	claims, err := m.ParseAccessToken(access.Token)
	if err != nil {
		t.Fatalf("ParseAccessToken: %v", err)
	}
	if claims.UserID != userID || claims.Role != domain.RoleMerchant {
		t.Errorf("claims = %+v, want user %s role %q", claims, userID, domain.RoleMerchant)
	}
}

func TestParseAccessTokenExpiry(t *testing.T) {
	clock := testNow
	m := newTestManager(t, 1, &clock)
	access, err := m.NewAccessToken(uuid.Must(uuid.NewV7()), domain.RoleUser)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}

	clock = testNow.Add(AccessTokenTTL - time.Second)
	if _, err := m.ParseAccessToken(access.Token); err != nil {
		t.Errorf("one second before expiry: unexpected error: %v", err)
	}

	clock = testNow.Add(AccessTokenTTL)
	if _, err := m.ParseAccessToken(access.Token); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("at expiry: err = %v, want ErrInvalidToken", err)
	}
}

func TestParseAccessTokenRejectsForgedTokens(t *testing.T) {
	clock := testNow
	m := newTestManager(t, 1, &clock)
	userID := uuid.Must(uuid.NewV7())
	valid, err := m.NewAccessToken(userID, domain.RoleUser)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}

	otherKey, err := newTestManager(t, 2, &clock).NewAccessToken(userID, domain.RoleUser)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}

	// Claim yang sah, ditandatangani dengan cara yang tidak kita izinkan.
	claims := accessClaims{
		Role: domain.RoleAdmin,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   userID.String(),
			ExpiresAt: jwt.NewNumericDate(testNow.Add(time.Hour)),
		},
	}
	signWith := func(method jwt.SigningMethod, key any) string {
		t.Helper()
		signed, err := jwt.NewWithClaims(method, claims).SignedString(key)
		if err != nil {
			t.Fatalf("sign with %s: %v", method.Alg(), err)
		}
		return signed
	}

	tests := []struct {
		name  string
		token string
	}{
		{name: "empty", token: ""},
		{name: "not a jwt", token: "pws_rt_abc"},
		{name: "signed with another secret", token: otherKey.Token},
		{name: "payload changed to admin", token: withPayload(t, valid.Token, strings.Replace(payloadOf(t, valid.Token), `"role":"user"`, `"role":"admin"`, 1))},
		// Serangan klasik JWT: header "alg": "none" dan tanpa tanda tangan sama sekali.
		{name: "alg none", token: signWith(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType)},
		// Kunci sama, algoritma beda: tetap ditolak karena hanya HS256 yang diizinkan.
		{name: "alg HS512", token: signWith(jwt.SigningMethodHS512, bytes.Repeat([]byte{1}, SecretSize))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := m.ParseAccessToken(tt.token); !errors.Is(err, ErrInvalidToken) {
				t.Errorf("err = %v, want ErrInvalidToken", err)
			}
		})
	}
}

func TestParseAccessTokenRejectsInvalidClaims(t *testing.T) {
	clock := testNow
	m := newTestManager(t, 1, &clock)
	valid := jwt.RegisteredClaims{
		Issuer:    issuer,
		Subject:   uuid.Must(uuid.NewV7()).String(),
		ExpiresAt: jwt.NewNumericDate(testNow.Add(time.Hour)),
	}

	tests := []struct {
		name   string
		modify func(c *accessClaims)
	}{
		{name: "wrong issuer", modify: func(c *accessClaims) { c.Issuer = "someone-else" }},
		{name: "missing expiry", modify: func(c *accessClaims) { c.ExpiresAt = nil }},
		{name: "subject not uuid", modify: func(c *accessClaims) { c.Subject = "42" }},
		{name: "unknown role", modify: func(c *accessClaims) { c.Role = "superuser" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims := accessClaims{Role: domain.RoleUser, RegisteredClaims: valid}
			tt.modify(&claims)
			// Ditandatangani dengan kunci yang benar: yang diuji hanya isi claim-nya.
			signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secret)
			if err != nil {
				t.Fatalf("sign: %v", err)
			}
			if _, err := m.ParseAccessToken(signed); !errors.Is(err, ErrInvalidToken) {
				t.Errorf("err = %v, want ErrInvalidToken", err)
			}
		})
	}
}

func TestNewRefreshToken(t *testing.T) {
	clock := testNow
	m := newTestManager(t, 1, &clock)

	refresh := m.NewRefreshToken()

	if !strings.HasPrefix(refresh.Token, refreshTokenPrefix) || len(refresh.Token) != len(refreshTokenPrefix)+tokenLength {
		t.Errorf("Token = %q, want %q + %d characters", refresh.Token, refreshTokenPrefix, tokenLength)
	}
	if refresh.Hash != HashRefreshToken(refresh.Token) {
		t.Errorf("Hash = %q, want SHA-256 of Token", refresh.Hash)
	}
	if want := testNow.Add(RefreshTokenTTL); !refresh.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", refresh.ExpiresAt, want)
	}

	if other := m.NewRefreshToken(); other.Token == refresh.Token {
		t.Error("two refresh tokens are identical")
	}
}

func TestHashRefreshToken(t *testing.T) {
	// Nilai referensi dari: printf 'pws_rt_test' | sha256sum
	const want = "a29cddacc74c66fe2b3370120feb367454cf070b2c9a26d854eff2f6622c478a"
	if got := HashRefreshToken("pws_rt_test"); got != want {
		t.Errorf("HashRefreshToken = %q, want %q", got, want)
	}
}

// payloadOf mengembalikan bagian tengah JWT (header.payload.signature) dalam bentuk JSON.
func payloadOf(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return string(payload)
}

// withPayload mengganti payload JWT, tetapi memakai tanda tangan lama.
func withPayload(t *testing.T, token, payload string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if !strings.Contains(payload, `"role":"admin"`) {
		t.Fatalf("payload was not modified: %s", payload)
	}
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(payload))
	return strings.Join(parts, ".")
}
