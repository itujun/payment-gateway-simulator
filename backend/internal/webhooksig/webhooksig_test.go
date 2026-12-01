package webhooksig

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	secret = "whsec_test"
	// Dihitung terpisah: python3 hmac.new(b"whsec_test", b"1760000000." + body, sha256)
	// dan openssl dgst -sha256 -hmac whsec_test. Merchant di bahasa lain bisa mencocokkan
	// implementasinya dengan nilai ini.
	knownSig = "8f0d197099df96cc553919608b76bbb5b68420f6f29a2794dd930dd99c1ea691"
)

var (
	t0   = time.Unix(1_760_000_000, 0)
	body = []byte(`{"type":"payment.succeeded"}`)
)

func TestSign_KnownVector(t *testing.T) {
	want := "t=1760000000,v1=" + knownSig
	if got := Sign(secret, t0, body); got != want {
		t.Fatalf("Sign = %q, want %q", got, want)
	}
	// Pecahan detik dan zona tidak berpengaruh: t selalu detik Unix.
	wib := time.FixedZone("WIB", 7*60*60)
	if got := Sign(secret, t0.Add(900*time.Millisecond).In(wib), body); got != want {
		t.Errorf("Sign with sub-second WIB time = %q, want %q", got, want)
	}
}

func TestVerify(t *testing.T) {
	valid := Sign(secret, t0, body)
	other := Sign("whsec_other", t0, body)
	tests := []struct {
		name   string
		secret string
		header string
		body   []byte
		now    time.Time
		want   error
	}{
		{"valid", secret, valid, body, t0, nil},
		{"merchant clock ahead within tolerance", secret, valid, body, t0.Add(5 * time.Minute), nil},
		{"merchant clock behind within tolerance", secret, valid, body, t0.Add(-5 * time.Minute), nil},
		{"spaces around parts", secret, "t=1760000000 , v1=" + knownSig, body, t0, nil},
		{"unknown key ignored", secret, valid + ",v0=abc", body, t0, nil},
		{"matching v1 last", secret, other + ",v1=" + knownSig, body, t0, nil},
		{"matching v1 first", secret, valid + other[len("t=1760000000"):], body, t0, nil},
		{"other secret", "whsec_other", valid, body, t0, ErrMismatch},
		{"body changed", secret, valid, []byte(`{"type":"payment.failed"}`), t0, ErrMismatch},
		{"body reformatted", secret, valid, []byte(`{"type": "payment.succeeded"}`), t0, ErrMismatch},
		{"timestamp replaced", secret, "t=1760000001,v1=" + knownSig, body, t0, ErrMismatch},
		{"truncated v1", secret, "t=1760000000,v1=" + knownSig[:62], body, t0, ErrMismatch},
		{"replay after tolerance", secret, valid, body, t0.Add(5*time.Minute + time.Second), ErrExpired},
		{"timestamp too far ahead", secret, valid, body, t0.Add(-5*time.Minute - time.Second), ErrExpired},
		{"empty", secret, "", body, t0, ErrMalformed},
		{"without v1", secret, "t=1760000000", body, t0, ErrMalformed},
		{"without t", secret, "v1=" + knownSig, body, t0, ErrMalformed},
		{"two t", secret, "t=1760000000,t=1760000000,v1=" + knownSig, body, t0, ErrMalformed},
		{"t not a number", secret, "t=soon,v1=" + knownSig, body, t0, ErrMalformed},
		{"v1 not hex", secret, "t=1760000000,v1=zz", body, t0, ErrMalformed},
		{"v1 empty", secret, "t=1760000000,v1=", body, t0, ErrMalformed},
		{"part without equals", secret, valid + ",junk", body, t0, ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Verify(tt.secret, tt.header, tt.body, tt.now, DefaultTolerance)
			if !errors.Is(err, tt.want) {
				t.Errorf("Verify = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestVerify_ExpiredOnlyAfterSignatureMatches(t *testing.T) {
	// Header palsu yang juga kedaluwarsa harus dilaporkan sebagai tidak cocok: t hanya
	// bermakna bila tanda tangannya sah.
	header := "t=1760000000,v1=" + strings.Repeat("0", 64)
	if err := Verify(secret, header, body, t0.Add(time.Hour), DefaultTolerance); !errors.Is(err, ErrMismatch) {
		t.Errorf("Verify = %v, want %v", err, ErrMismatch)
	}
}

func TestSign_DependsOnEveryInput(t *testing.T) {
	base := Sign(secret, t0, body)
	variants := map[string]string{
		"secret": Sign("whsec_tesT", t0, body),
		"time":   Sign(secret, t0.Add(time.Second), body),
		"body":   Sign(secret, t0, []byte(string(body)+" ")),
	}
	for name, got := range variants {
		if got == base {
			t.Errorf("changing %s did not change the signature", name)
		}
	}
}
