//go:build integration

package httphandler

import (
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
	"github.com/itujun/payment-gateway-simulator/backend/internal/testredis"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	// Zona dipaksa WIB supaya cek created_at berakhiran Z tetap bermakna di runner CI yang
	// zonanya sudah UTC (sama dengan TestMain repository).
	time.Local = time.FixedZone("WIB", 7*60*60)
	// Package ini memakai PostgreSQL dan Redis. testdb.Run dan testredis.Run masing-masing
	// memanggil m.Run, jadi di sini m.Run dipanggil sekali lalu kedua container dibersihkan.
	code := m.Run()
	testredis.Cleanup()
	testdb.Cleanup()
	os.Exit(code)
}
