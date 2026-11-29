// Package callbackurl memeriksa bentuk URL webhook merchant. Satu aturan untuk semua tempat
// callback diisi: override per invoice (create payment, T2.2) dan callback default merchant
// (dashboard, T2.16).
//
// Ini hanya pemeriksaan bentuk. Penolakan IP privat/loopback (SSRF) dilakukan saat koneksi
// webhook dibuat (T2.15), karena alamat DNS bisa berubah setelah URL ini diperiksa.
package callbackurl

import (
	"errors"
	"net/url"
)

// MaxLength adalah batas panjang URL dalam byte, batas praktis yang diterima browser dan server.
const MaxLength = 2048

var (
	// ErrInvalid berarti teks bukan URL http/https absolut yang sah: tanpa skema, tanpa host,
	// terlalu panjang, skema lain (mis. ftp), atau memuat userinfo (user:password@).
	ErrInvalid = errors.New("callbackurl: invalid callback url")
	// ErrHTTPSRequired berarti URL memakai http padahal https diwajibkan (production).
	ErrHTTPSRequired = errors.New("callbackurl: https required")
)

// Validate memeriksa raw yang sudah di-trim pemanggil. requireHTTPS menolak http, dinyalakan di
// production supaya payload webhook (berisi signature HMAC) tidak terkirim tanpa enkripsi.
// Di development http tetap boleh, mis. untuk penerima webhook lokal.
func Validate(raw string, requireHTTPS bool) error {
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
		return nil
	case "http":
		if requireHTTPS {
			return ErrHTTPSRequired
		}
		return nil
	default:
		return ErrInvalid
	}
}
