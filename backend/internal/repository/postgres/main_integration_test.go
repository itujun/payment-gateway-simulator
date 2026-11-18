//go:build integration

package postgres_test

import (
	"os"
	"testing"
	"time"

	"github.com/itujun/payment-gateway-simulator/backend/internal/testdb"
)

func TestMain(m *testing.M) {
	// pgx mengembalikan timestamptz dalam zona lokal mesin. Zona dipaksa WIB supaya test UTC
	// (assertUTC) tetap bermakna di runner CI yang zonanya sudah UTC.
	time.Local = time.FixedZone("WIB", 7*60*60)
	os.Exit(testdb.Run(m))
}
