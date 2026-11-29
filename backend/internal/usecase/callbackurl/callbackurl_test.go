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
		name         string
		raw          string
		requireHTTPS bool
		want         error
	}{
		{name: "https", raw: "https://toko.example/webhook", requireHTTPS: true},
		{name: "https with port and query", raw: "https://toko.example:8443/hooks?src=paywaysim", requireHTTPS: true},
		{name: "http in development", raw: "http://localhost:9000/webhook"},
		{name: "http in production", raw: "http://toko.example/webhook", requireHTTPS: true, want: ErrHTTPSRequired},
		{name: "at length limit", raw: atLimit, requireHTTPS: true},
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Validate(tt.raw, tt.requireHTTPS); !errors.Is(err, tt.want) {
				t.Errorf("Validate(%.40q, https=%v) = %v, want %v", tt.raw, tt.requireHTTPS, err, tt.want)
			}
		})
	}
}
