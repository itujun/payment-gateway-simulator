//go:build integration

// Package testdb menyediakan PostgreSQL asli untuk integration test (build tag integration).
//
// Satu container dijalankan per package test, dan semua migration dipasang sekali ke database
// template. Setiap test lalu mendapat database salinan template sendiri, jadi data dan trigger
// satu test tidak terlihat oleh test lain. Membuat salinan jauh lebih cepat daripada menjalankan
// ulang migration.
package testdb

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// image sama dengan docker-compose.yml dan job migrations di CI.
const image = "postgres:18-alpine"

const templateName = "paywaysim_template"

var (
	startOnce sync.Once
	startErr  error
	container *tcpostgres.PostgresContainer
	// baseURL menunjuk database bawaan container; path-nya diganti untuk database lain.
	baseURL *url.URL
	// admin dipakai untuk CREATE DATABASE dan DROP DATABASE.
	admin *pgxpool.Pool
	// createMu membuat salinan template dibuat bergiliran: PostgreSQL menolak CREATE DATABASE
	// bila template sedang dipakai sesi lain, termasuk CREATE DATABASE lain.
	createMu sync.Mutex
)

// Run menjalankan test satu package lalu mematikan container. Dipanggil dari TestMain:
//
//	func TestMain(m *testing.M) { os.Exit(testdb.Run(m)) }
//
// Package yang juga memakai testredis memanggil m.Run sendiri, lalu Cleanup kedua package.
func Run(m *testing.M) int {
	code := m.Run()
	Cleanup()
	return code
}

// Cleanup menutup koneksi dan mematikan container. Aman dipanggil walau container tidak pernah
// dinyalakan (tidak ada test yang memanggil New).
func Cleanup() {
	if admin != nil {
		admin.Close()
	}
	if container != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := container.Terminate(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "testdb: terminate container: %v\n", err)
		}
	}
}

// New mengembalikan pool ke database baru berisi semua migration, tanpa data.
// Database dan pool dihapus otomatis saat test selesai.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()

	startOnce.Do(func() { startErr = start() })
	if startErr != nil {
		t.Fatalf("testdb: %v", startErr)
	}

	ctx := context.Background()
	name := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	createMu.Lock()
	_, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+
		" TEMPLATE "+pgx.Identifier{templateName}.Sanitize())
	createMu.Unlock()
	if err != nil {
		t.Fatalf("testdb: create database: %v", err)
	}

	pool, err := pgxpool.New(ctx, databaseURL(name))
	if err != nil {
		t.Fatalf("testdb: connect: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		// FORCE memutus koneksi yang masih terbuka, mis. pool yang ditutup oleh test itu sendiri.
		if _, err := admin.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("testdb: drop database: %v", err)
		}
	})
	return pool
}

func start() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var err error
	container, err = tcpostgres.Run(ctx, image, tcpostgres.BasicWaitStrategies())
	if err != nil {
		return fmt.Errorf("start postgres container: %w", err)
	}
	connString, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return fmt.Errorf("connection string: %w", err)
	}
	if baseURL, err = url.Parse(connString); err != nil {
		return fmt.Errorf("parse connection string: %w", err)
	}
	if admin, err = pgxpool.New(ctx, connString); err != nil {
		return fmt.Errorf("connect: %w", err)
	}

	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{templateName}.Sanitize()); err != nil {
		return fmt.Errorf("create template database: %w", err)
	}
	return migrate(ctx, databaseURL(templateName))
}

// migrate menjalankan semua file *.up.sql sesuai urutan nomor. Exec tanpa argumen memakai
// simple protocol, jadi satu file berisi banyak statement berjalan sebagai satu transaksi implisit,
// sama seperti CLI migrate.
func migrate(ctx context.Context, dsn string) error {
	files, err := filepath.Glob(filepath.Join(migrationsDir(), "*.up.sql"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no migrations found in %s", migrationsDir())
	}
	slices.Sort(files)

	// Satu koneksi, ditutup sebelum template disalin (template tidak boleh punya sesi aktif).
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect template database: %w", err)
	}
	// Bila Close gagal, CREATE DATABASE dari template di New ikut gagal dengan pesan jelas.
	defer func() { _ = conn.Close(ctx) }()

	for _, file := range files {
		sql, err := os.ReadFile(file) //nolint:gosec // G304 path dari Glob folder migration proyek, bukan input user
		if err != nil {
			return err
		}
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("migration %s: %w", filepath.Base(file), err)
		}
	}
	return nil
}

// migrationsDir mencari folder migration relatif terhadap file ini, jadi test bisa dijalankan
// dari package mana pun.
func migrationsDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "db", "migrations")
}

func databaseURL(name string) string {
	u := *baseURL
	u.Path = "/" + name
	return u.String()
}
