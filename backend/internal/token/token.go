// Package token membuat dan memeriksa token sesi login dashboard:
// access token (JWT berumur pendek) dan refresh token (acak, hash-nya disimpan di database).
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
)

// SecretSize adalah panjang kunci HMAC dalam byte. HS256 memakai SHA-256,
// jadi kunci 32 byte (256 bit) sudah sepadan dengan kekuatan algoritmanya.
const SecretSize = 32

const (
	// AccessTokenTTL dibuat pendek karena JWT tidak bisa dicabut: token yang dicuri
	// hanya berguna sampai umurnya habis.
	AccessTokenTTL = 15 * time.Minute
	// RefreshTokenTTL lebih panjang karena token ini dicatat di database dan bisa dicabut.
	RefreshTokenTTL = 7 * 24 * time.Hour

	issuer = "paywaysim"
	// "rt" berarti refresh token, sejalan dengan "pws_sk_" untuk API key merchant.
	refreshTokenPrefix = "pws_rt_"
	// 32 byte acak: mustahil ditebak, jadi SHA-256 tanpa salt sudah cukup (sama seperti API key).
	randomBytes = 32
)

// ErrInvalidToken berarti access token rusak, diubah, kedaluwarsa, atau dibuat dengan kunci lain.
var ErrInvalidToken = errors.New("token: invalid access token")

// AccessToken adalah JWT yang dikirim client di header Authorization.
type AccessToken struct {
	Token     string
	ExpiresAt time.Time
}

// RefreshToken dikirim ke client sekali. Database hanya menyimpan Hash.
type RefreshToken struct {
	Token     string
	Hash      string
	ExpiresAt time.Time
}

// Claims adalah isi access token yang sudah terverifikasi.
type Claims struct {
	UserID uuid.UUID
	Role   domain.Role
}

// accessClaims adalah isi JWT. Payload JWT hanya di-encode base64, bukan dienkripsi:
// siapa pun bisa membacanya, jadi jangan pernah taruh data rahasia di sini.
type accessClaims struct {
	Role domain.Role `json:"role"`
	jwt.RegisteredClaims
}

// Manager menandatangani dan memeriksa token dengan satu kunci rahasia.
type Manager struct {
	secret []byte
	// now bisa diganti di test supaya waktu kedaluwarsa bisa diuji tanpa menunggu.
	now func() time.Time
}

// NewManager membuat Manager dengan kunci HMAC (tepat SecretSize byte).
func NewManager(secret []byte) (*Manager, error) {
	if len(secret) != SecretSize {
		return nil, fmt.Errorf("token: secret must be %d bytes, got %d", SecretSize, len(secret))
	}
	return &Manager{secret: secret, now: time.Now}, nil
}

// NewAccessToken membuat JWT HS256 untuk user dengan role tertentu.
func (m *Manager) NewAccessToken(userID uuid.UUID, role domain.Role) (AccessToken, error) {
	now := m.now()
	claims := accessClaims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(AccessTokenTTL)),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secret)
	if err != nil {
		return AccessToken{}, fmt.Errorf("token: sign access token: %w", err)
	}
	// JWT menyimpan waktu dalam detik, jadi ExpiresAt diambil dari claim yang sudah dibulatkan.
	return AccessToken{Token: signed, ExpiresAt: claims.ExpiresAt.Time}, nil
}

// ParseAccessToken memeriksa tanda tangan, algoritma, issuer, dan waktu kedaluwarsa,
// lalu mengembalikan isinya. Semua kegagalan dibungkus ErrInvalidToken.
func (m *Manager) ParseAccessToken(raw string) (Claims, error) {
	var claims accessClaims
	_, err := jwt.ParseWithClaims(raw, &claims,
		func(*jwt.Token) (any, error) { return m.secret, nil },
		// Tanpa daftar ini, penyerang bisa mengirim token dengan "alg": "none" (tanpa tanda tangan)
		// atau algoritma lain yang tidak kita pakai.
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(issuer),
		// Token tanpa exp akan dianggap berlaku selamanya, jadi wajib ada.
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(m.now),
	)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: subject is not a uuid", ErrInvalidToken)
	}
	if !claims.Role.Valid() {
		return Claims{}, fmt.Errorf("%w: unknown role %q", ErrInvalidToken, claims.Role)
	}
	return Claims{
		UserID: userID,
		Role:   claims.Role,
	}, nil
}

// NewRefreshToken membuat refresh token acak beserta hash dan waktu kedaluwarsanya.
func (m *Manager) NewRefreshToken() RefreshToken {
	refreshToken := refreshTokenPrefix + randomToken()
	return RefreshToken{
		Token:     refreshToken,
		Hash:      HashRefreshToken(refreshToken),
		ExpiresAt: m.now().Add(RefreshTokenTTL),
	}
}

// HashRefreshToken mengembalikan SHA-256 (hex) dari refresh token. Hasilnya deterministik,
// jadi bisa dipakai mencari token yang dikirim client di database.
func HashRefreshToken(refreshToken string) string {
	sum := sha256.Sum256([]byte(refreshToken))
	return hex.EncodeToString(sum[:])
}

// randomToken mengembalikan randomBytes byte acak dalam base64url tanpa padding (aman di cookie).
func randomToken() string {
	b := make([]byte, randomBytes)
	// Sejak Go 1.24, crypto/rand.Read tidak pernah mengembalikan error.
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
