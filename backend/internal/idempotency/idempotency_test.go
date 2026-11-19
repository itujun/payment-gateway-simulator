package idempotency

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestValidateValue(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "uuid", value: "0b6f8a3e-1c2d-4e5f-8a9b-0c1d2e3f4a5b"},
		{name: "single character", value: "a"},
		{name: "punctuation", value: "order:42/retry_1"},
		// Batas ditulis literal, bukan MaxKeyLength, supaya perubahan konstanta ikut tertangkap.
		{name: "max length", value: strings.Repeat("k", 255)},
		{name: "empty", value: "", wantErr: true},
		{name: "too long", value: strings.Repeat("k", 256), wantErr: true},
		{name: "space", value: "order 42", wantErr: true},
		{name: "newline", value: "order\n42", wantErr: true},
		{name: "non-ASCII", value: "pesanan-é", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateValue(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateValue() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrInvalidKey) {
				t.Errorf("error = %v, want wrapping ErrInvalidKey", err)
			}
		})
	}
}

func TestValidateEndpoint(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{name: "wallet-transfer"},
		{name: "refund2"},
		{name: "", wantErr: true},
		{name: "Wallet-Transfer", wantErr: true},
		{name: "wallet:transfer", wantErr: true},
		{name: "/wallet/transfer", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateEndpoint(tt.name); (err != nil) != tt.wantErr {
				t.Errorf("ValidateEndpoint(%q) error = %v, wantErr %v", tt.name, err, tt.wantErr)
			}
		})
	}
}

func TestKey_ReferenceID(t *testing.T) {
	base := Key{Subject: "0198f3a4-7b2c-7d1e-9f00-1a2b3c4d5e6f", Endpoint: "wallet-transfer", Value: "abc"}

	// Nilai referensi dikunci: bila namespace atau susunan Key berubah, retry lama tidak lagi
	// dikenali backstop UNIQUE di database. Dihitung dengan Python:
	// uuid.uuid5(UUID("6f1c2a9e-4b7d-4e3a-9c85-2d0f7b1e5a43"), "0198f3a4-...:wallet-transfer:abc")
	want := uuid.MustParse("be01c3ef-c79a-5798-b858-165096fdef04")
	if got := base.ReferenceID(); got != want {
		t.Errorf("ReferenceID() = %s, want %s", got, want)
	}
	if got := base.ReferenceID(); got.Version() != 5 {
		t.Errorf("version = %d, want 5", got.Version())
	}

	others := map[string]Key{
		"other subject":  {Subject: "0198f3a4-7b2c-7d1e-9f00-000000000000", Endpoint: base.Endpoint, Value: base.Value},
		"other endpoint": {Subject: base.Subject, Endpoint: "refund", Value: base.Value},
		"other value":    {Subject: base.Subject, Endpoint: base.Endpoint, Value: "abd"},
	}
	for name, other := range others {
		if other.ReferenceID() == base.ReferenceID() {
			t.Errorf("%s: ReferenceID() equals base", name)
		}
	}
}

func TestRequestHash(t *testing.T) {
	const path = "/api/v1/wallet/transfer"
	base := RequestHash(path, []byte(`{"to":"sari@example.com","amount":"10000.00"}`))

	if len(base) != 64 {
		t.Fatalf("len = %d, want 64 hex characters", len(base))
	}

	same := map[string]string{
		"key order":  `{"amount":"10000.00","to":"sari@example.com"}`,
		"whitespace": "{\n  \"to\": \"sari@example.com\",\n  \"amount\": \"10000.00\"\n}\n",
	}
	for name, body := range same {
		if got := RequestHash(path, []byte(body)); got != base {
			t.Errorf("%s: hash differs from base", name)
		}
	}

	different := map[string]struct {
		path string
		body string
	}{
		"other amount":    {path, `{"to":"sari@example.com","amount":"10000.01"}`},
		"other recipient": {path, `{"to":"budi@example.com","amount":"10000.00"}`},
		"extra field":     {path, `{"to":"sari@example.com","amount":"10000.00","note":"x"}`},
		"other path":      {"/api/v1/payments/1/refund", `{"to":"sari@example.com","amount":"10000.00"}`},
	}
	for name, tt := range different {
		if got := RequestHash(tt.path, []byte(tt.body)); got == base {
			t.Errorf("%s: hash equals base", name)
		}
	}
}

func TestCanonicalBody(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "sorts keys", body: `{"b":1,"a":2}`, want: `{"a":2,"b":1}`},
		{name: "sorts nested keys", body: `{"z":{"y":1,"x":2},"a":[{"d":1,"c":2}]}`, want: `{"a":[{"c":2,"d":1}],"z":{"x":2,"y":1}}`},
		{name: "keeps number text", body: `{"n":12345678901234567890.10}`, want: `{"n":12345678901234567890.10}`},
		{name: "empty body kept", body: ``, want: ``},
		{name: "invalid JSON kept", body: `{"a":`, want: `{"a":`},
		{name: "trailing data kept", body: `{"a":1}{"b":2}`, want: `{"a":1}{"b":2}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(canonicalBody([]byte(tt.body))); got != tt.want {
				t.Errorf("canonicalBody(%q) = %q, want %q", tt.body, got, tt.want)
			}
		})
	}
}

func TestRequestHash_SeparatesPathAndBody(t *testing.T) {
	// Tanpa pemisah, "/a" + "b" dan "/ab" + "" sama-sama menjadi "/ab".
	if RequestHash("/a", []byte("b")) == RequestHash("/ab", nil) {
		t.Error("path and body are not separated")
	}
}
