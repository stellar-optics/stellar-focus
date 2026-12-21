// Package endpoint redacts credentials from network endpoints before they are
// written into fixtures, manifests and simulation captures.
//
// An endpoint is provenance, not a secret: the scheme and host identify where
// a fixture came from, while userinfo, query values and key-like path
// segments can carry API keys and passwords that must not reach a public
// repository.
package endpoint

import (
	"net/url"
	"strings"
)

// Redacted is the placeholder substituted for a credential.
const Redacted = "REDACTED"

// Redact returns endpoint with userinfo removed, query values replaced,
// fragments dropped and key-like path segments masked. The scheme, host,
// port and benign path segments are kept.
func Redact(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.Contains(trimmed, "://") {
		return redactWithoutScheme(trimmed)
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		// Never echo an unparsable value: it may contain credentials.
		return Redacted
	}

	u.User = nil
	u.Fragment = ""
	u.RawFragment = ""
	u.RawQuery = redactQuery(u.RawQuery)
	u.Path = redactPath(u.Path)
	u.RawPath = ""
	return u.String()
}

// LooksCredentialed reports whether Redact would change raw, which is the
// signal the fixture linter uses to flag a stored endpoint.
func LooksCredentialed(raw string) bool {
	return Redact(raw) != strings.TrimSpace(raw)
}

// redactQuery masks every query parameter value while keeping the parameter
// names. A query that cannot be parsed is dropped rather than risk leaking.
func redactQuery(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return ""
	}
	for key, values := range q {
		for i := range values {
			values[i] = Redacted
		}
		q[key] = values
	}
	return q.Encode()
}

// redactPath masks path segments that look like keys or secrets.
func redactPath(path string) string {
	if path == "" {
		return ""
	}
	parts := strings.Split(path, "/")
	for i, segment := range parts {
		if segment != "" && looksLikeKey(segment) {
			parts[i] = Redacted
		}
	}
	return strings.Join(parts, "/")
}

// redactWithoutScheme handles a local directory or a malformed URL.
func redactWithoutScheme(raw string) string {
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw = raw[:i]
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		query := raw[i+1:]
		raw = raw[:i]
		if redacted := redactQuery(query); redacted != "" {
			raw += "?" + redacted
		}
	}
	return redactPath(raw)
}

// looksLikeKey reports whether a path segment looks like a credential.
func looksLikeKey(segment string) bool {
	if segment == "" || segment == Redacted {
		return false
	}
	lower := strings.ToLower(segment)
	for _, marker := range []string{
		"secret", "token", "password", "passwd", "apikey", "api_key",
		"api-key", "credential", "privatekey", "private_key", "accesskey",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	for _, prefix := range []string{"sk_", "pk_", "rk_", "ghp_", "gho_", "akia", "bearer"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	if len(segment) >= 16 && isTokenLike(segment) {
		return true
	}
	return false
}

// isTokenLike reports whether s consists only of characters commonly found
// in opaque keys and identifiers.
func isTokenLike(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.', r == '+', r == '=', r == '~', r == '%':
		default:
			return false
		}
	}
	return true
}
