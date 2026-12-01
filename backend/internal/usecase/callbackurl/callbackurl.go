// Package callbackurl memeriksa URL webhook merchant. Satu aturan untuk semua tempat callback
// diisi: override per invoice (create payment, T2.2) dan callback default merchant (dashboard,
// T2.16).
//
// Selain bentuk URL, host yang jelas mengarah ke jaringan internal (localhost, IP literal privat)
// langsung ditolak supaya merchant tahu saat itu juga. Ini bukan penjaga utama SSRF: nama domain
// publik bisa diarahkan DNS ke IP privat setelah URL ini diperiksa, jadi IP tujuan diperiksa lagi
// saat koneksi webhook dibuat (T2.15b).
package callbackurl

import (
	"errors"
	"net/url"

	"github.com/itujun/payment-gateway-simulator/backend/internal/netguard"
)

// MaxLength adalah batas panjang URL dalam byte, batas praktis yang diterima browser dan server.
const MaxLength = 2048

var (
	// ErrInvalid berarti teks bukan URL http/https absolut yang sah: tanpa skema, tanpa host,
	// terlalu panjang, skema lain (mis. ftp), atau memuat userinfo (user:password@).
	ErrInvalid = errors.New("callbackurl: invalid callback url")
	// ErrHTTPSRequired berarti URL memakai http padahal https diwajibkan (production).
	ErrHTTPSRequired = errors.New("callbackurl: https required")
	// ErrPrivateTarget berarti host mengarah ke localhost atau jaringan privat (lihat
	// netguard.BlockedHost), padahal Policy.AllowPrivate mati.
	ErrPrivateTarget = errors.New("callbackurl: private target")
)

// Policy adalah aturan yang bergantung pada lingkungan server.
type Policy struct {
	// RequireHTTPS menolak http, dinyalakan di production supaya payload webhook (berisi
	// signature HMAC) tidak terkirim tanpa enkripsi.
	RequireHTTPS bool
	// AllowPrivate menerima localhost dan IP privat, hanya untuk development (penerima webhook
	// di laptop). Config menolak nilai true di production.
	AllowPrivate bool
}

// Validate memeriksa raw yang sudah di-trim pemanggil. Pemeriksaan berurutan: bentuk URL, skema,
// lalu host, jadi URL yang rusak selalu ErrInvalid.
func Validate(raw string, p Policy) error {
	if len(raw) > MaxLength {
		return ErrInvalid
	}
	u, err := url.Parse(raw)
	// User != nil: kredensial di dalam URL akan ikut tersimpan di database dan tercatat di log.
	if err != nil || u.Host == "" || u.User != nil {
		return ErrInvalid
	}
	switch u.Scheme {
	case "https":
		// Boleh di semua lingkungan; host tetap diperiksa di bawah.
	case "http":
		if p.RequireHTTPS {
			return ErrHTTPSRequired
		}
	default:
		return ErrInvalid
	}
	// Hostname membuang port dan kurung siku IPv6: "[::1]:9000" menjadi "::1".
	if !p.AllowPrivate && netguard.BlockedHost(u.Hostname()) {
		return ErrPrivateTarget
	}
	return nil
}
