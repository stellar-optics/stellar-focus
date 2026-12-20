package capture

import (
	"bufio"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// AWS credentials resolved through the standard environment and shared
// credentials-file chain, without pulling the AWS SDK into the library.
type awsCredentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// loadAWSCredentials resolves credentials from the environment first, then
// from the shared credentials file (AWS_SHARED_CREDENTIALS_FILE or
// ~/.aws/credentials) for the configured AWS_PROFILE.
func loadAWSCredentials() (awsCredentials, bool) {
	if id := strings.TrimSpace(os.Getenv("AWS_ACCESS_KEY_ID")); id != "" {
		if secret := strings.TrimSpace(os.Getenv("AWS_SECRET_ACCESS_KEY")); secret != "" {
			return awsCredentials{
				AccessKeyID:     id,
				SecretAccessKey: secret,
				SessionToken:    strings.TrimSpace(os.Getenv("AWS_SESSION_TOKEN")),
			}, true
		}
	}

	path := strings.TrimSpace(os.Getenv("AWS_SHARED_CREDENTIALS_FILE"))
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return awsCredentials{}, false
		}
		path = filepath.Join(home, ".aws", "credentials")
	}
	profile := strings.TrimSpace(os.Getenv("AWS_PROFILE"))
	if profile == "" {
		profile = "default"
	}
	creds, ok := parseAWSCredentialsFile(path, profile)
	return creds, ok
}

// parseAWSCredentialsFile reads one profile from an AWS INI credentials file.
func parseAWSCredentialsFile(path, profile string) (awsCredentials, bool) {
	file, err := os.Open(path)
	if err != nil {
		return awsCredentials{}, false
	}
	defer file.Close()

	var (
		inProfile bool
		creds     awsCredentials
	)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "["), "]"))
			inProfile = name == profile
			continue
		}
		if !inProfile {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		switch key {
		case "aws_access_key_id":
			creds.AccessKeyID = value
		case "aws_secret_access_key":
			creds.SecretAccessKey = value
		case "aws_session_token":
			creds.SessionToken = value
		}
	}
	if creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
		return awsCredentials{}, false
	}
	return creds, true
}

// awsRegion returns the configured region, defaulting to us-east-1 where the
// standard S3 endpoint lives.
func awsRegion() string {
	if region := strings.TrimSpace(os.Getenv("AWS_REGION")); region != "" {
		return region
	}
	if region := strings.TrimSpace(os.Getenv("AWS_DEFAULT_REGION")); region != "" {
		return region
	}
	return "us-east-1"
}

// signAWSV4 signs an S3 GET request with AWS Signature Version 4.
func signAWSV4(req *http.Request, creds awsCredentials, region string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	date := amzDate[:8]
	const emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", emptyPayloadHash)
	if creds.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", creds.SessionToken)
	}

	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	headers := map[string]string{
		"host":                 req.URL.Host,
		"x-amz-content-sha256": emptyPayloadHash,
		"x-amz-date":           amzDate,
	}
	if creds.SessionToken != "" {
		headers["x-amz-security-token"] = creds.SessionToken
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name)
		canonicalHeaders.WriteByte(':')
		canonicalHeaders.WriteString(strings.TrimSpace(headers[name]))
		canonicalHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(names, ";")

	canonicalRequest := strings.Join([]string{
		http.MethodGet,
		canonicalURI,
		req.URL.Query().Encode(),
		canonicalHeaders.String(),
		signedHeaders,
		emptyPayloadHash,
	}, "\n")

	scope := date + "/" + region + "/s3/aws4_request"
	requestHash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(requestHash[:]),
	}, "\n")

	signingKey := hmacSHA256([]byte("AWS4"+creds.SecretAccessKey), date)
	signingKey = hmacSHA256(signingKey, region)
	signingKey = hmacSHA256(signingKey, "s3")
	signingKey = hmacSHA256(signingKey, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))

	req.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		creds.AccessKeyID, scope, signedHeaders, signature))
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// googleCredentials is the JSON shape shared by a GCP service-account key
// and the application-default credentials file gcloud writes.
type googleCredentials struct {
	Type         string `json:"type"`
	ClientEmail  string `json:"client_email"`
	PrivateKey   string `json:"private_key"`
	TokenURI     string `json:"token_uri"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
}

// googleCredentialsPath resolves the standard Google credential file:
// GOOGLE_APPLICATION_CREDENTIALS, then the gcloud application-default file.
func googleCredentialsPath() string {
	if path := strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	adc := filepath.Join(home, ".config", "gcloud", "application_default_credentials.json")
	if _, err := os.Stat(adc); err == nil {
		return adc
	}
	return ""
}

// googleAccessToken exchanges the configured credentials for an OAuth2
// access token with read-only Storage scope.
func googleAccessToken(ctx context.Context, client *http.Client) (string, time.Duration, error) {
	path := googleCredentialsPath()
	if path == "" {
		return "", 0, fmt.Errorf("missing Google Cloud credentials: GOOGLE_APPLICATION_CREDENTIALS is not set " +
			"and no application-default credentials were found")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, fmt.Errorf("reading Google Cloud credentials %s: %w", path, err)
	}
	var creds googleCredentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return "", 0, fmt.Errorf("parsing Google Cloud credentials %s: %w", path, err)
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	tokenURI := creds.TokenURI
	if tokenURI == "" {
		tokenURI = "https://oauth2.googleapis.com/token"
	}
	form := url.Values{}
	switch creds.Type {
	case "service_account":
		assertion, err := googleServiceAccountAssertion(creds, tokenURI)
		if err != nil {
			return "", 0, err
		}
		form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
		form.Set("assertion", assertion)
	case "authorized_user":
		if creds.RefreshToken == "" || creds.ClientID == "" {
			return "", 0, fmt.Errorf("Google Cloud credentials %s have no refresh token", path)
		}
		form.Set("grant_type", "refresh_token")
		form.Set("client_id", creds.ClientID)
		form.Set("client_secret", creds.ClientSecret)
		form.Set("refresh_token", creds.RefreshToken)
	default:
		return "", 0, fmt.Errorf("unsupported Google Cloud credential type %q in %s", creds.Type, path)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, fmt.Errorf("creating Google token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("requesting Google access token: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, fmt.Errorf("reading Google token response: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return "", 0, fmt.Errorf("Google token endpoint returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", 0, fmt.Errorf("parsing Google token response: %w", err)
	}
	if tokenResp.AccessToken == "" {
		return "", 0, fmt.Errorf("Google token endpoint returned no access token")
	}
	ttl := time.Duration(tokenResp.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = time.Hour
	}
	return tokenResp.AccessToken, ttl, nil
}

// googleServiceAccountAssertion builds the RS256-signed JWT a service
// account uses to obtain an access token.
func googleServiceAccountAssertion(creds googleCredentials, aud string) (string, error) {
	if creds.ClientEmail == "" || creds.PrivateKey == "" {
		return "", errors.New("Google service-account credentials are missing client_email or private_key")
	}
	key, err := parseRSAPrivateKey([]byte(creds.PrivateKey))
	if err != nil {
		return "", fmt.Errorf("parsing Google service-account private key: %w", err)
	}

	now := time.Now().Unix()
	header, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"iss":   creds.ClientEmail,
		"scope": "https://www.googleapis.com/auth/devstorage.read_only",
		"aud":   aud,
		"iat":   now,
		"exp":   now + 3600,
	})
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." +
		base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("signing Google service-account assertion: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func parseRSAPrivateKey(data []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block found")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("private key is not RSA")
		}
		return rsaKey, nil
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}
