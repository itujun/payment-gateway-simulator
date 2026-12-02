// Command admin membuat akun admin PayWaySim. Tidak ada endpoint register admin (sengaja):
// akun operator hanya dibuat oleh orang yang punya akses ke server dan database.
//
//	printf '%s\n' "$ADMIN_PASSWORD" | go run ./cmd/admin -email admin@paywaysim.id
//
// Password dibaca dari baris pertama stdin, bukan dari argumen, supaya tidak tercatat di riwayat
// shell maupun daftar proses (ps). Hanya butuh DATABASE_URL.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/config"
	"github.com/itujun/payment-gateway-simulator/backend/internal/domain"
	"github.com/itujun/payment-gateway-simulator/backend/internal/password"
	"github.com/itujun/payment-gateway-simulator/backend/internal/repository/postgres"
	"github.com/itujun/payment-gateway-simulator/backend/internal/usecase/auth"
)

// Batas waktu seluruh perintah: koneksi database, hashing, dan INSERT.
const commandTimeout = 10 * time.Second

const usage = `cara pakai: printf '%s\n' "$ADMIN_PASSWORD" | go run ./cmd/admin -email admin@paywaysim.id`

// adminInput adalah isi perintah yang sudah dibaca, sebelum database disentuh.
type adminInput struct {
	email    string
	password string
}

// adminRegistrar dipenuhi *auth.AdminRegistrar; di test diganti fake.
type adminRegistrar interface {
	Register(ctx context.Context, email, password string) (domain.User, error)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "admin:", err)
		os.Exit(1)
	}
}

func run() error {
	// Input diperiksa lebih dulu: salah ketik flag tidak perlu menunggu koneksi database.
	in, err := parseInput(os.Args[1:], os.Stdin)
	if err != nil {
		return err
	}
	databaseURL, err := config.LoadDatabaseURL()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	pool, err := postgres.NewPool(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	registrar := auth.NewAdminRegistrar(postgres.NewUserRepository(pool), password.Hasher{})
	return createAdmin(ctx, registrar, in, os.Stdout)
}

// parseInput membaca flag -email dan password dari baris pertama stdin.
func parseInput(args []string, stdin io.Reader) (adminInput, error) {
	flags := flag.NewFlagSet("admin", flag.ContinueOnError)
	// Pesan bawaan flag dibuang; error dikembalikan bersama contoh pemakaian.
	flags.SetOutput(io.Discard)
	email := flags.String("email", "", "email akun admin baru")
	if err := flags.Parse(args); err != nil {
		return adminInput{}, fmt.Errorf("%w\n%s", err, usage)
	}
	if flags.NArg() > 0 {
		// Menangkap password yang terlanjur ditulis sebagai argumen. Nilainya sengaja tidak dicetak.
		return adminInput{}, fmt.Errorf("ada argumen di luar -email; password dikirim lewat stdin, bukan argumen\n%s", usage)
	}
	if *email == "" {
		return adminInput{}, fmt.Errorf("flag -email wajib diisi\n%s", usage)
	}

	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return adminInput{}, fmt.Errorf("read password: %w", err)
	}
	// Hanya akhir baris yang dibuang; spasi adalah bagian sah dari password.
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		return adminInput{}, fmt.Errorf("password wajib dikirim lewat stdin\n%s", usage)
	}
	return adminInput{email: *email, password: pw}, nil
}

// createAdmin membuat akunnya dan menerjemahkan error usecase ke pesan untuk operator.
func createAdmin(ctx context.Context, registrar adminRegistrar, in adminInput, out io.Writer) error {
	admin, err := registrar.Register(ctx, in.email, in.password)
	switch {
	case errors.Is(err, auth.ErrInvalidEmail):
		return fmt.Errorf("email tidak valid: %w", err)
	case errors.Is(err, auth.ErrInvalidPassword):
		return fmt.Errorf("password harus 8-128 karakter dan memuat minimal satu huruf dan satu angka: %w", err)
	case errors.Is(err, domain.ErrEmailAlreadyExists):
		return fmt.Errorf("email %s sudah terdaftar: %w", in.email, err)
	case err != nil:
		return fmt.Errorf("create admin: %w", err)
	}
	_, err = fmt.Fprintf(out, "admin dibuat: %s (%s)\n", admin.Email, admin.ID)
	return err
}
