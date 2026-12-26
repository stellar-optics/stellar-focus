package capture_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

// TestRPCSourceCancelInterruptsBackoff covers the path `focus capture` takes:
// the context has to reach the retry transport through rpcclient.
func TestRPCSourceCancelInterruptsBackoff(t *testing.T) {
	t.Parallel()

	srv, _ := newRetryServer(t, http.StatusTooManyRequests, 100, 20)
	src := capture.NewRPCSourceWithRetry(capture.NetworkTestnet, srv.URL, time.Minute, capture.DefaultRetryConfig)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := src.NetworkPassphrase(ctx); err == nil {
		t.Fatal("expected an error from a cancelled call")
	}
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("returned after %s, the backoff was not interrupted", took)
	}
}
