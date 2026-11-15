// Package password meng-hash dan memverifikasi password dengan Argon2id.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// params adalah parameter Argon2id. Nilainya ikut tersimpan di dalam hash.
type params struct {
	memoryKiB   uint32
	iterations  uint32
	parallelism uint8
}

// defaultParams adalah konfigurasi minimum rekomendasi OWASP (19 MiB, 2 iterasi, 1 thread):
// cukup mahal bagi penyerang, tapi tetap ringan untuk VPS kecil.
var defaultParams = params{memoryKiB: 19 * 1024, iterations: 2, parallelism: 1}

const (
	saltLength = 16
	keyLength  = 32
)

// ErrMalformedHash berarti string hash bukan format PHC Argon2id yang dikenali.
var ErrMalformedHash = errors.New("password: malformed argon2id hash")

// Format PHC memakai base64 tanpa padding "=".
var b64 = base64.RawStdEncoding

// Hash mengembalikan hash Argon2id dalam format PHC, contohnya
// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>.
// Salt acak membuat dua password yang sama menghasilkan hash berbeda.
func Hash(password string) string {
	salt := make([]byte, saltLength)
	// Sejak Go 1.24, crypto/rand.Read tidak pernah mengembalikan error.
	_, _ = rand.Read(salt)
	return hashWith(password, salt, defaultParams)
}

// Hasher membungkus Hash dan Verify sebagai method, supaya bisa di-inject ke usecase
// lewat interface. Struct kosong: tidak ada state, semua parameter ada di dalam hash.
type Hasher struct{}

// Hash memanggil fungsi Hash.
func (Hasher) Hash(password string) string { return Hash(password) }

// Verify memanggil fungsi Verify.
func (Hasher) Verify(password, encoded string) (bool, error) { return Verify(password, encoded) }

func hashWith(password string, salt []byte, p params) string {
	key := argon2.IDKey([]byte(password), salt, p.iterations, p.memoryKiB, p.parallelism, keyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.memoryKiB, p.iterations, p.parallelism,
		b64.EncodeToString(salt), b64.EncodeToString(key))
}

// Verify melaporkan apakah password cocok dengan hash. Parameter dibaca dari hash,
// jadi hash lama tetap bisa diverifikasi walaupun defaultParams dinaikkan.
// Password salah menghasilkan false tanpa error; error hanya untuk hash yang rusak.
func Verify(password, encoded string) (bool, error) {
	p, salt, key, err := decode(encoded)
	if err != nil {
		return false, err
	}
	candidate := argon2.IDKey([]byte(password), salt, p.iterations, p.memoryKiB, p.parallelism, keyLength)
	// Perbandingan waktu-konstan: lama proses tidak membocorkan berapa byte yang cocok.
	return subtle.ConstantTimeCompare(key, candidate) == 1, nil
}

// decode memecah "$argon2id$v=19$m=..,t=..,p=..$salt$hash" menjadi bagian-bagiannya.
func decode(encoded string) (params, []byte, []byte, error) {
	var p params

	parts := strings.Split(encoded, "$")
	// Bagian pertama kosong karena string diawali "$".
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return p, nil, nil, ErrMalformedHash
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return p, nil, nil, ErrMalformedHash
	}

	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memoryKiB, &p.iterations, &p.parallelism); err != nil {
		return p, nil, nil, ErrMalformedHash
	}
	// argon2.IDKey panic bila iterasi atau thread nol, jadi ditolak di sini.
	if p.memoryKiB == 0 || p.iterations == 0 || p.parallelism == 0 {
		return p, nil, nil, ErrMalformedHash
	}

	salt, err := b64.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return p, nil, nil, ErrMalformedHash
	}
	key, err := b64.DecodeString(parts[5])
	if err != nil || len(key) != keyLength {
		return p, nil, nil, ErrMalformedHash
	}
	return p, salt, key, nil
}
