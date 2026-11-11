package password

import (
	"errors"
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	encoded := Hash("rahasia123")

	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash %q does not use the PHC format with default params", encoded)
	}

	tests := []struct {
		name     string
		password string
		want     bool
	}{
		{name: "correct password", password: "rahasia123", want: true},
		{name: "wrong password", password: "rahasia124", want: false},
		{name: "different case", password: "Rahasia123", want: false},
		{name: "empty password", password: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Verify(tt.password, encoded)
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if got != tt.want {
				t.Errorf("Verify(%q) = %v, want %v", tt.password, got, tt.want)
			}
		})
	}
}

func TestHash_UsesRandomSalt(t *testing.T) {
	first, second := Hash("rahasia123"), Hash("rahasia123")
	if first == second {
		t.Error("two hashes of the same password are equal, salt is not random")
	}
}

// Hash lama harus tetap valid setelah defaultParams dinaikkan.
func TestVerify_ReadsParamsFromHash(t *testing.T) {
	weaker := params{memoryKiB: 8 * 1024, iterations: 1, parallelism: 1}
	encoded := hashWith("rahasia123", []byte("0123456789abcdef"), weaker)

	ok, err := Verify("rahasia123", encoded)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !ok {
		t.Error("Verify rejected a hash made with older params")
	}
}

// Hash dibuat oleh library lain (argon2-cffi, Python) dengan parameter yang sama.
// Ini membuktikan format PHC kita standar, bukan hanya cocok dengan dirinya sendiri.
func TestVerify_ReferenceHash(t *testing.T) {
	const reference = "$argon2id$v=19$m=19456,t=2,p=1$l8d80UBTWAVKVFqlI1IJhw$GuieI/C/MLMowBCmSbwuadTbamcr01uf6rPc+mSlCmY"

	ok, err := Verify("rahasia123", reference)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !ok {
		t.Error("Verify rejected a hash from argon2-cffi")
	}
}

func TestVerify_MalformedHash(t *testing.T) {
	valid := Hash("rahasia123")
	parts := strings.Split(valid, "$")
	salt, key := parts[4], parts[5]

	tests := []struct {
		name    string
		encoded string
	}{
		{name: "empty", encoded: ""},
		{name: "plain text", encoded: "rahasia123"},
		{name: "bcrypt hash", encoded: "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"},
		{name: "argon2i variant", encoded: "$argon2i$v=19$m=19456,t=2,p=1$" + salt + "$" + key},
		{name: "old version", encoded: "$argon2id$v=16$m=19456,t=2,p=1$" + salt + "$" + key},
		{name: "missing params", encoded: "$argon2id$v=19$" + salt + "$" + key},
		{name: "zero iterations", encoded: "$argon2id$v=19$m=19456,t=0,p=1$" + salt + "$" + key},
		{name: "zero parallelism", encoded: "$argon2id$v=19$m=19456,t=2,p=0$" + salt + "$" + key},
		{name: "invalid salt base64", encoded: "$argon2id$v=19$m=19456,t=2,p=1$!!!$" + key},
		{name: "short key", encoded: "$argon2id$v=19$m=19456,t=2,p=1$" + salt + "$" + key[:10]},
		{name: "extra section", encoded: valid + "$extra"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := Verify("rahasia123", tt.encoded)
			if !errors.Is(err, ErrMalformedHash) {
				t.Errorf("err = %v, want ErrMalformedHash", err)
			}
			if ok {
				t.Error("Verify returned true for a malformed hash")
			}
		})
	}
}
