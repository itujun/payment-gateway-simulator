package callbackurl

import (
	"errors"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	// atLimit tepat 2048 byte; ditulis dengan angka literal supaya salah ketik konstanta tertangkap.
	atLimit := "https://toko.example/" + strings.Repeat("a", 2048-len("https://toko.example/"))
	tests := []struct {
		name   string
		raw    string
		policy Policy
		want   error
	}{
		{name: "https", raw: "https://toko.example/webhook", policy: Policy{RequireHTTPS: true}},
		{name: "https with port and query", raw: "https://toko.example:8443/hooks?src=paywaysim", policy: Policy{RequireHTTPS: true}},
		{name: "http in development", raw: "http://toko.example:9000/webhook"},
		{name: "http in production", raw: "http://toko.example/webhook", policy: Policy{RequireHTTPS: true}, want: ErrHTTPSRequired},
		{name: "at length limit", raw: atLimit, policy: Policy{RequireHTTPS: true}},
		{name: "over length limit", raw: atLimit + "a", want: ErrInvalid},
		{name: "empty", raw: "", want: ErrInvalid},
		{name: "path only", raw: "/webhook", want: ErrInvalid},
		{name: "without scheme", raw: "toko.example/webhook", want: ErrInvalid},
		{name: "scheme without host", raw: "https://", want: ErrInvalid},
		{name: "other scheme", raw: "ftp://toko.example/webhook", want: ErrInvalid},
		{name: "javascript scheme", raw: "javascript:alert(1)", want: ErrInvalid},
		{name: "user and password", raw: "https://user:rahasia@toko.example/webhook", want: ErrInvalid},
		{name: "user only", raw: "https://user@toko.example/webhook", want: ErrInvalid},
		{name: "broken escape", raw: "https://toko.example/%zz", want: ErrInvalid},
		{name: "control character", raw: "https://toko.example/web\nhook", want: ErrInvalid},

		// Host internal ditolak kecuali AllowPrivate (development).
		{name: "localhost", raw: "http://localhost:9000/webhook", want: ErrPrivateTarget},
		{name: "localhost allowed", raw: "http://localhost:9000/webhook", policy: Policy{AllowPrivate: true}},
		{name: "loopback ip", raw: "https://127.0.0.1/webhook", want: ErrPrivateTarget},
		{name: "loopback ipv6", raw: "https://[::1]:8443/webhook", want: ErrPrivateTarget},
		{name: "cloud metadata", raw: "http://169.254.169.254/latest/meta-data", want: ErrPrivateTarget},
		{name: "private network", raw: "https://10.0.0.5/webhook", want: ErrPrivateTarget},
		{name: "numeric loopback", raw: "http://2130706433/webhook", want: ErrPrivateTarget},
		{name: "upper case localhost", raw: "https://LOCALHOST/webhook", want: ErrPrivateTarget},
		{name: "private ip allowed", raw: "http://192.168.1.10/webhook", policy: Policy{AllowPrivate: true}},
		{name: "public ip", raw: "https://8.8.8.8/webhook", policy: Policy{RequireHTTPS: true}},
		// Urutan pemeriksaan: skema dulu, baru host.
		{name: "http localhost in production", raw: "http://localhost/webhook", policy: Policy{RequireHTTPS: true}, want: ErrHTTPSRequired},
		// AllowPrivate tidak melonggarkan aturan lain.
		{name: "allow private keeps https rule", raw: "http://localhost/webhook", policy: Policy{RequireHTTPS: true, AllowPrivate: true}, want: ErrHTTPSRequired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Validate(tt.raw, tt.policy); !errors.Is(err, tt.want) {
				t.Errorf("Validate(%.40q, %+v) = %v, want %v", tt.raw, tt.policy, err, tt.want)
			}
		})
	}
}
