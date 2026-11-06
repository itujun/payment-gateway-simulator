package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestServe_StopsCleanlyWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	server := &http.Server{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second}

	result := make(chan error, 1)
	go func() { result <- serve(ctx, server, zap.NewNop()) }()

	cancel()

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("serve returned an error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop after the context was cancelled")
	}
}
