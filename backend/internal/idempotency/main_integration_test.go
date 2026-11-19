//go:build integration

package idempotency_test

import (
	"os"
	"testing"

	"github.com/itujun/payment-gateway-simulator/backend/internal/testredis"
)

func TestMain(m *testing.M) {
	os.Exit(testredis.Run(m))
}
