// Package idempotency mencegah request yang di-retry diproses dua kali. Setiap request
// membawa Idempotency-Key dari client; hasil pertama disimpan di Redis lalu diputar ulang
// untuk request berikutnya dengan key dan isi yang sama.
package idempotency

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"

	"github.com/google/uuid"
)

// MaxKeyLength sama dengan batas Stripe. UUID (36 karakter) sudah lebih dari cukup.
const MaxKeyLength = 255

// ErrInvalidKey berarti Idempotency-Key dari client tidak bisa dipakai.
var ErrInvalidKey = errors.New("invalid idempotency key")

// validEndpoint sama dengan aturan nama rule rate limit: titik dua dilarang karena
// dipakai sebagai pemisah bagian key Redis.
var validEndpoint = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// referenceNamespace adalah namespace UUIDv5 untuk reference_id. JANGAN PERNAH diubah:
// nilai lain menghasilkan reference_id berbeda untuk key yang sama, sehingga backstop
// UNIQUE (reference_id, type) di database tidak lagi mengenali retry yang lama.
var referenceNamespace = uuid.MustParse("6f1c2a9e-4b7d-4e3a-9c85-2d0f7b1e5a43")

// Key mengidentifikasi satu operasi: milik siapa, di endpoint mana, dengan key apa dari client.
// Subjek dan endpoint ikut menjadi bagian key, jadi dua user (atau dua endpoint) yang kebetulan
// memakai key sama tidak saling bertabrakan.
type Key struct {
	// Subject adalah pemilik request, mis. ID user. Diisi server, bukan client.
	Subject string
	// Endpoint adalah nama operasi yang tetap, mis. "wallet-transfer", bukan path URL.
	Endpoint string
	// Value adalah isi header Idempotency-Key dari client.
	Value string
}

// ValidateValue memeriksa isi header dari client: 1 sampai MaxKeyLength karakter ASCII
// yang terlihat (tanpa spasi). Error-nya membungkus ErrInvalidKey.
func ValidateValue(value string) error {
	if value == "" {
		return fmt.Errorf("%w: empty", ErrInvalidKey)
	}
	if len(value) > MaxKeyLength {
		return fmt.Errorf("%w: longer than %d characters", ErrInvalidKey, MaxKeyLength)
	}
	for i := range len(value) {
		if value[i] < '!' || value[i] > '~' {
			return fmt.Errorf("%w: only visible ASCII characters are allowed", ErrInvalidKey)
		}
	}
	return nil
}

// ValidateEndpoint memeriksa nama endpoint. Nama yang salah adalah bug penyusunan route,
// bukan input client.
func ValidateEndpoint(name string) error {
	if !validEndpoint.MatchString(name) {
		return fmt.Errorf("endpoint name %q must match %s", name, validEndpoint)
	}
	return nil
}

// String menyusun subjek, endpoint, dan key dengan pemisah titik dua. Subjek (UUID) dan
// endpoint tidak memuat titik dua, jadi hanya bagian terakhir yang bebas dan hasilnya
// tidak pernah tertukar antara dua Key yang berbeda.
func (k Key) String() string {
	return k.Subject + ":" + k.Endpoint + ":" + k.Value
}

// ReferenceID adalah reference_id transaksi untuk operasi ini: UUIDv5, selalu sama untuk Key
// yang sama. Bila Redis kehilangan catatannya, retry tetap menghasilkan reference_id yang sama
// dan ditolak UNIQUE (reference_id, type) di database.
func (k Key) ReferenceID() uuid.UUID {
	return uuid.NewSHA1(referenceNamespace, []byte(k.String()))
}

// RequestHash adalah sidik jari request: SHA-256 dari parameter route dan body kanonik. Dipakai
// untuk mengenali key yang dipakai ulang untuk request lain.
//
// Path lengkap sengaja tidak ikut: operasinya sudah dibedakan nama endpoint di Key, dan satu
// endpoint boleh punya beberapa pintu (mis. create payment lewat API key dan dashboard), yang
// harus saling memutar ulang. Parameter route tetap ikut, supaya key yang sama untuk invoice lain
// (mis. :id berbeda dengan body kosong) dikenali sebagai request lain, bukan replay.
func RequestHash(params map[string]string, body []byte) string {
	h := sha256.New()
	names := slices.Sorted(maps.Keys(params))
	// Setiap nama dan nilai ditulis dengan panjangnya lebih dulu, supaya batasnya tidak bisa
	// digeser: {"a": "bc"} tidak sama dengan {"ab": "c"}.
	// hash.Hash tidak pernah mengembalikan error dari Write, jadi hasilnya tidak perlu dicek.
	h.Write(fmt.Appendf(nil, "%d", len(names)))
	for _, name := range names {
		h.Write(fmt.Appendf(nil, ":%d:%s:%d:%s", len(name), name, len(params[name]), params[name]))
	}
	// Byte nol memisahkan parameter dan body.
	h.Write([]byte{0})
	h.Write(canonicalBody(body))
	return hex.EncodeToString(h.Sum(nil))
}

// canonicalBody menulis ulang body JSON dengan urutan field terurut dan tanpa spasi, jadi
// {"b":2, "a":1} dan {"a":1,"b":2} dianggap sama. Body yang bukan JSON dipakai apa adanya;
// handler yang akan menolaknya.
func canonicalBody(body []byte) []byte {
	decoder := json.NewDecoder(bytes.NewReader(body))
	// UseNumber menyimpan angka sebagai teks aslinya, supaya tidak dibulatkan lewat float64.
	decoder.UseNumber()

	var value any
	if decoder.Decode(&value) != nil {
		return body
	}
	// Ada sisa setelah JSON pertama (mis. dua objek berurutan): bukan satu JSON yang utuh.
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return body
	}
	// json.Marshal mengurutkan key map, jadi hasilnya selalu sama untuk isi yang sama.
	canonical, err := json.Marshal(value)
	if err != nil {
		return body
	}
	return canonical
}
