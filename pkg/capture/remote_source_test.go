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

// TestSignV4 checks the signer against AWS's published examples.
func TestSignV4(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, url, service string
		creds              awsCredentials
		at                 time.Time
		headers            map[string]string
		want               string
	}{
		{
			name:    "aws4 test suite get-vanilla",
			url:     "https://example.amazonaws.com/",
			service: "service",
			creds:   awsCredentials{accessKey: "AKIDEXAMPLE", secretKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"},
			at:      time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC),
			want:    "SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31",
		},
		{
			name:    "S3 GET Object example",
			url:     "https://examplebucket.s3.amazonaws.com/test.txt",
			service: "s3",
			creds:   awsCredentials{accessKey: "AKIAIOSFODNN7EXAMPLE", secretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"},
			at:      time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC),
			headers: map[string]string{"Range": "bytes=0-9", "X-Amz-Content-Sha256": emptyPayloadHash},
			want:    "SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, tc.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			for name, value := range tc.headers {
				req.Header.Set(name, value)
			}
			signV4(req, tc.creds, "us-east-1", tc.service, tc.at)
			if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, tc.want) {
				t.Errorf("Authorization = %q, want it to end %q", got, tc.want)
			}
		})
	}
}

// remoteEnv clears every variable the providers read, so a developer's own
// cloud credentials never reach a test.
func remoteEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
		"AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ENDPOINT_URL", "FOCUS_REMOTE_ANONYMOUS",
		"GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_OAUTH_ACCESS_TOKEN"} {
		t.Setenv(name, env[name])
	}
}

// objectServer records the last request and answers with status.
func objectServer(t *testing.T, status int) (*httptest.Server, **http.Request) {
	t.Helper()
	last := new(*http.Request)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*last = r
		w.WriteHeader(status)
		_, _ = w.Write([]byte("data"))
	}))
	t.Cleanup(srv.Close)
	return srv, last
}

func TestS3EndpointURL(t *testing.T) {
	srv, last := objectServer(t, http.StatusOK)
	remoteEnv(t, map[string]string{
		"AWS_ACCESS_KEY_ID": "minio", "AWS_SECRET_ACCESS_KEY": "secret", "AWS_SESSION_TOKEN": "session",
		"AWS_REGION": "eu-west-1", "AWS_ENDPOINT_URL": srv.URL,
	})

	data, err := NewS3Provider().ReadObject(context.Background(), "s3://bucket/dir/a b+c.xdr")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "data" {
		t.Errorf("data = %q", data)
	}
	got := *last
	if path := got.URL.EscapedPath(); path != "/bucket/dir/a%20b%2Bc.xdr" {
		t.Errorf("escaped path = %q", path)
	}
	if got.URL.Path != "/bucket/dir/a b+c.xdr" {
		t.Errorf("path = %q, the key did not round-trip", got.URL.Path)
	}
	auth := got.Header.Get("Authorization")
	for _, want := range []string{"Credential=minio/", "/eu-west-1/s3/aws4_request",
		"SignedHeaders=host;x-amz-content-sha256;x-amz-date;x-amz-security-token"} {
		if !strings.Contains(auth, want) {
			t.Errorf("Authorization %q does not contain %q", auth, want)
		}
	}
	if got.Header.Get("X-Amz-Security-Token") != "session" {
		t.Error("session token not sent")
	}
}

func TestAnonymousReadsSendNoCredentials(t *testing.T) {
	srv, last := objectServer(t, http.StatusOK)
	remoteEnv(t, map[string]string{
		"AWS_ACCESS_KEY_ID": "key", "AWS_SECRET_ACCESS_KEY": "secret",
		"GOOGLE_OAUTH_ACCESS_TOKEN": "token", "FOCUS_REMOTE_ANONYMOUS": "true",
	})

	for _, p := range []RemoteStorageProvider{&S3Provider{BaseURL: srv.URL}, &GCSProvider{BaseURL: srv.URL}} {
		if _, err := p.ReadObject(context.Background(), p.Scheme()+"://public/object"); err != nil {
			t.Fatal(err)
		}
		if auth := (*last).Header.Get("Authorization"); auth != "" {
			t.Errorf("%s sent Authorization %q in anonymous mode", p.Scheme(), auth)
		}
	}
}

func TestRemoteAccessDeniedNamesCredentialSource(t *testing.T) {
	srv, last := objectServer(t, http.StatusForbidden)
	remoteEnv(t, map[string]string{"GOOGLE_OAUTH_ACCESS_TOKEN": "token"})

	_, err := (&GCSProvider{BaseURL: srv.URL}).ReadObject(context.Background(), "gs://private/object")
	if !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("error = %v, want ErrAccessDenied", err)
	}
	if !strings.Contains(err.Error(), "HTTP 403, credentials: GOOGLE_OAUTH_ACCESS_TOKEN") {
		t.Errorf("error %q does not name the credential source", err)
	}
	if got := (*last).Header.Get("Authorization"); got != "Bearer token" {
		t.Errorf("Authorization = %q", got)
	}
}

func TestSignedRequestsDoNotFollowRedirects(t *testing.T) {
	other, last := objectServer(t, http.StatusOK)
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	t.Cleanup(srv.Close)
	remoteEnv(t, map[string]string{"AWS_ACCESS_KEY_ID": "key", "AWS_SECRET_ACCESS_KEY": "secret", "AWS_SESSION_TOKEN": "session"})

	_, err := (&S3Provider{BaseURL: srv.URL}).ReadObject(context.Background(), "s3://bucket/object")
	if err == nil || !strings.Contains(err.Error(), "status 307") {
		t.Fatalf("error = %v, want the redirect reported", err)
	}
	if *last != nil {
		t.Error("credentials followed the redirect")
	}
}

func TestGCSTokenFromMetadataServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Metadata-Flavor") != "Google" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"from-metadata"}`))
	}))
	t.Cleanup(srv.Close)
	remoteEnv(t, nil)
	t.Setenv("GCE_METADATA_HOST", strings.TrimPrefix(srv.URL, "http://"))

	token, source, err := gcsToken(context.Background())
	if err != nil || token != "from-metadata" || source != "the metadata server" {
		t.Errorf("gcsToken() = %q, %q, %v", token, source, err)
	}
}
