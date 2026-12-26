package capture

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestHTTPSourcesRejectOversizedBodies checks every capture path that reads an
// HTTP body stops at the limit with the typed error, instead of reading
// whatever the server sends into memory.
func TestHTTPSourcesRejectOversizedBodies(t *testing.T) {
	t.Setenv(MaxResponseBytesEnv, "1024")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 2048)))
	}))
	defer srv.Close()
	ctx := context.Background()

	reads := []struct {
		name string
		read func() error
	}{
		{name: "horizon", read: func() error {
			_, err := NewHorizonSource(NetworkTestnet, srv.URL, time.Second).Transaction(ctx, "abc")
			return err
		}},
		{name: "s3", read: func() error {
			_, err := (&S3Provider{BaseURL: srv.URL, HTTPClient: srv.Client()}).ReadObject(ctx, "s3://bucket/key")
			return err
		}},
		{name: "gcs", read: func() error {
			_, err := (&GCSProvider{BaseURL: srv.URL, HTTPClient: srv.Client()}).ReadObject(ctx, "gs://bucket/key")
			return err
		}},
		{name: "recording transport", read: func() error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			if err != nil {
				return err
			}
			resp, err := (&RecordingTransport{Base: http.DefaultTransport}).RoundTrip(req)
			if resp != nil {
				_ = resp.Body.Close()
			}
			return err
		}},
	}
	for _, r := range reads {
		t.Run(r.name, func(t *testing.T) {
			err := r.read()
			if !errors.Is(err, ErrResponseTooLarge) {
				t.Fatalf("error = %v, want ErrResponseTooLarge", err)
			}
			if !strings.Contains(err.Error(), "larger than 1024 bytes") || !strings.Contains(err.Error(), MaxResponseBytesEnv) {
				t.Errorf("message %q should give the limit and how to raise it", err)
			}
		})
	}
}

func TestReadBodyAcceptsABodyOfExactlyTheLimit(t *testing.T) {
	t.Setenv(MaxResponseBytesEnv, "1024")

	got, err := readBody(strings.NewReader(strings.Repeat("x", 1024)), "https://example.invalid")
	if err != nil || len(got) != 1024 {
		t.Errorf("readBody() = %d bytes, %v; want the whole 1024-byte body", len(got), err)
	}
}
