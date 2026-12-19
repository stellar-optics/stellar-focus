package capture

// Authentication for the remote sources: AWS Signature Version 4 for S3, and
// an OAuth access token for Google Cloud Storage. Both use the standard
// library only, rather than pulling in either cloud SDK.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrAccessDenied is returned when a cloud store refuses a remote object.
var ErrAccessDenied = errors.New("access denied")

// remoteAnonymousEnv selects unauthenticated reads of public buckets.
const remoteAnonymousEnv = "FOCUS_REMOTE_ANONYMOUS"

func remoteAnonymous(explicit bool) bool {
	//nolint:errcheck // an unset or unparsable value means false.
	env, _ := strconv.ParseBool(os.Getenv(remoteAnonymousEnv))
	return explicit || env
}

// escapeObjectKey percent-encodes a key segment by segment, keeping only the
// characters SigV4 leaves unencoded, so "a b+c" survives the round trip.
func escapeObjectKey(key string) string {
	var b strings.Builder
	for _, c := range []byte(key) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~', c == '/':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

type awsCredentials struct {
	accessKey, secretKey, sessionToken string
}

// emptyPayloadHash is the SHA-256 of a GET's empty body.
const emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// signV4 adds the X-Amz-Date, X-Amz-Security-Token and Authorization headers
// to a bodiless request without a query string. Every header already on req is
// signed, along with the host.
func signV4(req *http.Request, creds awsCredentials, region, service string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	req.Header.Set("X-Amz-Date", amzDate)
	if creds.sessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", creds.sessionToken)
	}

	values := map[string]string{"host": req.URL.Host}
	for name := range req.Header {
		values[strings.ToLower(name)] = strings.TrimSpace(req.Header.Get(name))
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)

	var headers strings.Builder
	for _, name := range names {
		headers.WriteString(name + ":" + values[name] + "\n")
	}
	signed := strings.Join(names, ";")

	payload := req.Header.Get("X-Amz-Content-Sha256")
	if payload == "" {
		payload = emptyPayloadHash
	}
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonical := strings.Join([]string{req.Method, path, "", headers.String(), signed, payload}, "\n")

	scope := strings.Join([]string{amzDate[:8], region, service, "aws4_request"}, "/")
	digest := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(digest[:])}, "\n")

	key := []byte("AWS4" + creds.secretKey)
	for _, part := range []string{amzDate[:8], region, service, "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		creds.accessKey, scope, signed, hex.EncodeToString(hmacSHA256(key, toSign))))
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// gcsToken finds an access token: GOOGLE_OAUTH_ACCESS_TOKEN, then the GCE
// metadata server, then gcloud. It reports which one supplied it.
func gcsToken(ctx context.Context) (token, source string, err error) {
	if token = os.Getenv("GOOGLE_OAUTH_ACCESS_TOKEN"); token != "" {
		return token, "GOOGLE_OAUTH_ACCESS_TOKEN", nil
	}
	if token = metadataToken(ctx); token != "" {
		return token, "the metadata server", nil
	}
	// The application-default form honours GOOGLE_APPLICATION_CREDENTIALS.
	for _, args := range [][]string{
		{"auth", "application-default", "print-access-token"},
		{"auth", "print-access-token"},
	} {
		out, err := exec.CommandContext(ctx, "gcloud", args...).Output()
		if token = strings.TrimSpace(string(out)); err == nil && token != "" {
			return token, "gcloud " + strings.Join(args, " "), nil
		}
	}
	return "", "", errors.New("missing Google Cloud credentials: set GOOGLE_OAUTH_ACCESS_TOKEN, " +
		"run on Google Cloud, or log in with gcloud (which also reads GOOGLE_APPLICATION_CREDENTIALS); " +
		"for a public bucket set " + remoteAnonymousEnv + "=true")
}

// metadataToken returns the token of the attached service account, or "" when
// there is no metadata server.
func metadataToken(ctx context.Context) string {
	host := os.Getenv("GCE_METADATA_HOST")
	if host == "" {
		host = "metadata.google.internal"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://"+host+"/computeMetadata/v1/instance/service-accounts/default/token", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&body) != nil {
		return ""
	}
	return body.AccessToken
}
