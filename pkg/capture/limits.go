package capture

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
)

// MaxResponseBytes is the largest HTTP response body a capture source reads.
// Endpoints are configured by the user but not trusted: a misbehaving or
// hostile server could otherwise stream until the process runs out of
// memory. It is far above any real transaction, ledger entry or archive
// object. The FOCUS_MAX_RESPONSE_BYTES environment variable overrides it.
var MaxResponseBytes int64 = 256 << 20

// MaxResponseBytesEnv names the environment variable that overrides
// MaxResponseBytes, in bytes.
const MaxResponseBytesEnv = "FOCUS_MAX_RESPONSE_BYTES"

// ErrResponseTooLarge is matched by errors.Is when a response body is larger
// than the limit.
var ErrResponseTooLarge = errors.New("response body is larger than the limit")

// ResponseTooLargeError reports a response body from URL larger than Limit
// bytes. errors.Is(err, ErrResponseTooLarge) matches it.
type ResponseTooLargeError struct {
	URL   string
	Limit int64
}

func (e *ResponseTooLargeError) Error() string {
	return fmt.Sprintf("response from %s is larger than %d bytes; raise %s if it is genuine",
		e.URL, e.Limit, MaxResponseBytesEnv)
}

// Is makes errors.Is(err, ErrResponseTooLarge) match.
func (e *ResponseTooLargeError) Is(target error) bool { return target == ErrResponseTooLarge }

// responseLimit is MaxResponseBytes, or the environment's override when it is
// a positive number.
func responseLimit() int64 {
	if v, err := strconv.ParseInt(os.Getenv(MaxResponseBytesEnv), 10, 64); err == nil && v > 0 {
		return v
	}
	return MaxResponseBytes
}

// readBody reads a response body from url, failing with
// ResponseTooLargeError instead of reading past the limit.
func readBody(body io.Reader, url string) ([]byte, error) {
	limit := responseLimit()
	// One byte past the limit tells a body of exactly the limit from a larger one.
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &ResponseTooLargeError{URL: url, Limit: limit}
	}
	return data, nil
}
