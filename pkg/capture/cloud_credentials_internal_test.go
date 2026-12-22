package capture

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAWSCredentialsFromEnvironment(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "env-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "env-secret")
	t.Setenv("AWS_SESSION_TOKEN", "env-token")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "missing"))

	creds, ok := loadAWSCredentials()
	if !ok {
		t.Fatal("loadAWSCredentials() found no credentials")
	}
	if creds.AccessKeyID != "env-key" || creds.SecretAccessKey != "env-secret" || creds.SessionToken != "env-token" {
		t.Errorf("loadAWSCredentials() = %+v, want environment credentials", creds)
	}
}

func TestLoadAWSCredentialsFromSharedFileAndProfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials")
	content := `[default]
aws_access_key_id = default-key
aws_secret_access_key = default-secret

[work]
# a comment
aws_access_key_id = work-key
aws_secret_access_key = work-secret
aws_session_token = work-token
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", path)
	t.Setenv("AWS_PROFILE", "work")

	creds, ok := loadAWSCredentials()
	if !ok {
		t.Fatal("loadAWSCredentials() found no credentials in the shared file")
	}
	if creds.AccessKeyID != "work-key" || creds.SecretAccessKey != "work-secret" || creds.SessionToken != "work-token" {
		t.Errorf("loadAWSCredentials() = %+v, want the work profile", creds)
	}
}

func TestSignAWSV4SetsAuthorizationHeader(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/some/key.xdr.zst", nil)
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	creds := awsCredentials{AccessKeyID: "AKIAEXAMPLE", SecretAccessKey: "secret", SessionToken: "token"}
	signAWSV4(req, creds, "us-east-1", fixed)

	auth := req.Header.Get("Authorization")
	for _, want := range []string{
		"AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/20261220/us-east-1/s3/aws4_request",
		"SignedHeaders=host;x-amz-content-sha256;x-amz-date;x-amz-security-token",
		"Signature=",
	} {
		if !strings.Contains(auth, want) {
			t.Errorf("Authorization = %q, want it to contain %q", auth, want)
		}
	}
	if req.Header.Get("X-Amz-Date") != "20261220T120000Z" {
		t.Errorf("X-Amz-Date = %q", req.Header.Get("X-Amz-Date"))
	}
	if req.Header.Get("X-Amz-Security-Token") != "token" {
		t.Errorf("X-Amz-Security-Token = %q", req.Header.Get("X-Amz-Security-Token"))
	}

	// A different region must produce a different signature.
	other, _ := http.NewRequest(http.MethodGet, req.URL.String(), nil)
	signAWSV4(other, creds, "eu-west-1", fixed)
	if other.Header.Get("Authorization") == auth {
		t.Error("signature did not depend on the region")
	}
}

func TestGoogleAccessTokenServiceAccount(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

	var gotForm url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotForm = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"ya29.test","expires_in":3600}`))
	}))
	defer server.Close()

	creds := googleCredentials{
		Type:        "service_account",
		ClientEmail: "focus@example.iam.gserviceaccount.com",
		PrivateKey:  string(pemKey),
		TokenURI:    server.URL,
	}
	path := filepath.Join(t.TempDir(), "service-account.json")
	data, _ := json.Marshal(creds)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)

	token, ttl, err := googleAccessToken(context.Background(), server.Client())
	if err != nil {
		t.Fatalf("googleAccessToken() error = %v", err)
	}
	if token != "ya29.test" || ttl != time.Hour {
		t.Errorf("googleAccessToken() = %q, %s; want ya29.test, 1h", token, ttl)
	}
	if gotForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		t.Errorf("grant_type = %q", gotForm.Get("grant_type"))
	}
	if parts := strings.Split(gotForm.Get("assertion"), "."); len(parts) != 3 {
		t.Errorf("assertion is not a three-part JWT: %q", gotForm.Get("assertion"))
	}
}

func TestGoogleAccessTokenAuthorizedUser(t *testing.T) {
	var gotForm url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotForm = r.PostForm
		_, _ = w.Write([]byte(`{"access_token":"ya29.adc","expires_in":1800}`))
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "adc.json")
	data, _ := json.Marshal(googleCredentials{
		Type:         "authorized_user",
		TokenURI:     server.URL,
		ClientID:     "client",
		ClientSecret: "secret",
		RefreshToken: "refresh",
	})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)

	token, _, err := googleAccessToken(context.Background(), server.Client())
	if err != nil {
		t.Fatalf("googleAccessToken() error = %v", err)
	}
	if token != "ya29.adc" {
		t.Errorf("token = %q, want ya29.adc", token)
	}
	if gotForm.Get("grant_type") != "refresh_token" || gotForm.Get("refresh_token") != "refresh" {
		t.Errorf("refresh form = %v", gotForm)
	}
}
