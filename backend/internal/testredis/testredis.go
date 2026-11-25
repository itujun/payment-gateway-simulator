//go:build integration

// Package testredis menyediakan Redis asli untuk integration test (build tag integration).
//
// Satu container dijalankan per package test dan dipakai bersama semua test di package itu.
// Redis tidak punya salinan template seperti testdb, jadi setiap test wajib memakai key
// yang unik (mis. berisi UUID acak) supaya tidak saling mengganggu.
package testredis

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

// image sama dengan docker-compose.yml.
const image = "redis:8-alpine"

var (
	startOnce sync.Once
	startErr  error
	container *tcredis.RedisContainer
	client    *goredis.Client
)

// Run menjalankan test satu package lalu mematikan container. Dipanggil dari TestMain:
//
//	func TestMain(m *testing.M) { os.Exit(testredis.Run(m)) }
//
// Package yang juga memakai testdb memanggil m.Run sendiri, lalu Cleanup kedua package.
func Run(m *testing.M) int {
	code := m.Run()
	Cleanup()
	return code
}

// Cleanup menutup client dan mematikan container. Aman dipanggil walau container tidak pernah
// dinyalakan (tidak ada test yang memanggil Client).
func Cleanup() {
	if client != nil {
		if err := client.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "testredis: close client: %v\n", err)
		}
	}
	if container != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := container.Terminate(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "testredis: terminate container: %v\n", err)
		}
	}
}

// Client mengembalikan client ke Redis bersama. Jangan ditutup oleh test; Run yang menutupnya.
func Client(t testing.TB) *goredis.Client {
	t.Helper()

	startOnce.Do(func() { startErr = start() })
	if startErr != nil {
		t.Fatalf("testredis: %v", startErr)
	}
	return client
}

func start() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var err error
	container, err = tcredis.Run(ctx, image)
	if err != nil {
		return fmt.Errorf("start redis container: %w", err)
	}
	url, err := container.ConnectionString(ctx)
	if err != nil {
		return fmt.Errorf("connection string: %w", err)
	}
	options, err := goredis.ParseURL(url)
	if err != nil {
		return fmt.Errorf("parse connection string: %w", err)
	}
	client = goredis.NewClient(options)
	if err := client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping redis: %w", err)
	}
	return nil
}
