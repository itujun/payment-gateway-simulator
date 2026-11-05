package redis

import (
	"context"
	"strings"
	"testing"
)

func TestNewClient_InvalidURLDoesNotLeakPassword(t *testing.T) {
	const password = "s3cret"

	_, err := NewClient(context.Background(), "redis://:"+password+"@local host:6379/0")
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if strings.Contains(err.Error(), password) {
		t.Errorf("error leaks the password: %v", err)
	}
}
