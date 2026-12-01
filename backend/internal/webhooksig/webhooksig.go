// Package webhooksig menandatangani webhook PayWaySim ke merchant dan memeriksanya kembali
// (pola Stripe):
//
//	PayWaySim-Signature: t=<unix detik>,v1=<hex HMAC-SHA256(secret, "<t>." + body)>
//
// Timestamp ikut ditandatangani, jadi webhook rekaman tidak bisa diputar ulang di luar
// toleransi waktu, dan body tidak bisa dipasangkan dengan timestamp lain.
package webhooksig

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Header adalah nama header HTTP yang membawa tanda tangan.
const Header = "PayWaySim-Signature"

// DefaultTolerance adalah selisih jam maksimum yang disarankan untuk merchant saat Verify.
const DefaultTolerance = 5 * time.Minute

var (
	// ErrMalformed berarti header tidak berbentuk t=...,v1=...
	ErrMalformed = errors.New("webhooksig: malformed signature header")
	// ErrMismatch berarti tidak ada v1 yang cocok: secret lain, body diubah, atau t diganti.
	ErrMismatch = errors.New("webhooksig: signature mismatch")
	// ErrExpired berarti tanda tangan sah, tetapi t terlalu jauh dari jam sekarang (replay).
	ErrExpired = errors.New("webhooksig: timestamp outside tolerance")
)

// Sign mengembalikan nilai header untuk body yang PERSIS akan dikirim. Body yang diubah
// sesudahnya, walau hanya spasi atau urutan field, membuat tanda tangan tidak cocok lagi.
func Sign(secret string, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac(secret, ts, body))
}

// Verify memeriksa header dari webhook yang diterima. Dipakai test dan sebagai contoh untuk
// merchant. Boleh ada beberapa v1 (mis. saat secret dirotasi), cukup satu yang cocok;
// key lain diabaikan supaya versi skema baru tidak mematahkan penerima lama.
func Verify(secret, header string, body []byte, now time.Time, tolerance time.Duration) error {
	var ts string
	var sigs [][]byte
	for part := range strings.SplitSeq(header, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return ErrMalformed
		}
		switch key {
		case "t":
			if ts != "" { // dua t: mana yang ditandatangani tidak jelas
				return ErrMalformed
			}
			ts = value
		case "v1":
			sig, err := hex.DecodeString(value)
			if err != nil || len(sig) == 0 {
				return ErrMalformed
			}
			sigs = append(sigs, sig)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return ErrMalformed
	}

	want := mac(secret, ts, body)
	matched := false
	for _, sig := range sigs {
		// hmac.Equal waktu jawabnya tidak bergantung pada posisi byte pertama yang beda.
		if hmac.Equal(sig, want) {
			matched = true
		}
	}
	if !matched {
		return ErrMismatch
	}
	// Waktu dicek setelah tanda tangan: t hanya bisa dipercaya bila memang ditandatangani.
	if d := now.Sub(time.Unix(sec, 0)); d > tolerance || d < -tolerance {
		return ErrExpired
	}
	return nil
}

// mac menghitung HMAC-SHA256(secret, ts + "." + body). Timestamp tidak pernah berisi titik,
// jadi titik pertama selalu batasnya: tanpa titik, ("1760000001", "2") dan ("176000000", "12")
// menjadi pesan yang sama.
func mac(secret, ts string, body []byte) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(ts))
	h.Write([]byte{'.'})
	h.Write(body)
	return h.Sum(nil)
}
