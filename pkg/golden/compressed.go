package golden

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// MaxDecompressedFixtureBytes is the default for MaxFixtureBytes, the most a
// compressed fixture may expand to.
const MaxDecompressedFixtureBytes = 64 << 20 // 64 MiB

// GzipSuffix marks a gzipped golden file, e.g. envelope.golden.json.gz.
const GzipSuffix = ".gz"

// ZstdSuffix marks a zstd-compressed golden file, e.g. envelope.golden.json.zst.
const ZstdSuffix = ".zst"

// gzipMagic and zstdMagic open every compressed stream of their kind, so a
// compressed file is recognised by what it is rather than by what it is
// called: a fixture renamed without its suffix still loads, and a mislabelled
// plain file is never handed to a decompressor.
var (
	gzipMagic = []byte{0x1f, 0x8b}
	// zstdMagic is the Zstandard frame magic number, 0xFD2FB528, in the
	// little-endian byte order it is stored in.
	zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}
)

// compression is how a fixture's bytes are stored, as told by its content.
type compression int

const (
	compressionNone compression = iota
	compressionGzip
	compressionZstd
)

// String names the storage form in lint messages.
func (c compression) String() string {
	switch c {
	case compressionGzip:
		return "gzip"
	case compressionZstd:
		return "zstd"
	default:
		return "uncompressed"
	}
}

// detectCompression reports how head, the first bytes of a fixture, is
// stored. It is the one place compression is decided, so ReadFile, the
// streaming diff reader and lint always agree, whatever the file is called.
func detectCompression(head []byte) compression {
	switch {
	case bytes.HasPrefix(head, gzipMagic):
		return compressionGzip
	case bytes.HasPrefix(head, zstdMagic):
		return compressionZstd
	default:
		return compressionNone
	}
}

// suffixCompression reports the storage form path's name promises.
func suffixCompression(path string) compression {
	switch {
	case strings.HasSuffix(path, GzipSuffix):
		return compressionGzip
	case strings.HasSuffix(path, ZstdSuffix):
		return compressionZstd
	default:
		return compressionNone
	}
}

// MaxFixtureBytes is the most a compressed fixture may expand to. Fixtures
// arrive in outside pull requests, and a few kilobytes of gzip or zstd can
// expand to gigabytes, so decompression stops here instead of exhausting the
// memory of whatever runs lint or verify. The FOCUS_MAX_FIXTURE_BYTES
// environment variable overrides it.
var MaxFixtureBytes int64 = MaxDecompressedFixtureBytes

// MaxFixtureBytesEnv names the environment variable that overrides
// MaxFixtureBytes, in bytes.
const MaxFixtureBytesEnv = "FOCUS_MAX_FIXTURE_BYTES"

// maxZstdWindow caps the window a zstd frame may ask the decoder to allocate.
// WriteFile's frames use a few megabytes; the format allows far more.
const maxZstdWindow = 64 << 20

// ErrFixtureTooLarge is matched by errors.Is when a fixture expands past the
// limit.
var ErrFixtureTooLarge = errors.New("fixture is larger than the decompression limit")

// FixtureTooLargeError reports a compressed fixture that expands past Limit
// bytes. errors.Is(err, ErrFixtureTooLarge) matches it.
type FixtureTooLargeError struct {
	Path  string
	Limit int64
}

func (e *FixtureTooLargeError) Error() string {
	return fmt.Sprintf("decompressing %s: expands past %d bytes; raise %s if the fixture is genuine",
		e.Path, e.Limit, MaxFixtureBytesEnv)
}

// Is makes errors.Is(err, ErrFixtureTooLarge) match.
func (e *FixtureTooLargeError) Is(target error) bool { return target == ErrFixtureTooLarge }

// fixtureLimit is MaxFixtureBytes, or the environment's override when it is
// a positive number.
func fixtureLimit() int64 {
	if v, err := strconv.ParseInt(os.Getenv(MaxFixtureBytesEnv), 10, 64); err == nil && v > 0 {
		return v
	}
	return MaxFixtureBytes
}

// limitedReader reads r until limit bytes, then fails with
// FixtureTooLargeError instead of returning more.
type limitedReader struct {
	r     io.Reader
	n     int64
	path  string
	limit int64
}

func newLimitedReader(path string, r io.Reader) *limitedReader {
	limit := fixtureLimit()
	// One byte past the limit tells a fixture of exactly the limit from a larger one.
	return &limitedReader{r: io.LimitReader(r, limit+1), path: path, limit: limit}
}

func (l *limitedReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.n += int64(n)
	if l.n > l.limit {
		return n - int(l.n-l.limit), &FixtureTooLargeError{Path: l.path, Limit: l.limit}
	}
	// A zstd frame that asks for a window or memory past the bound is the
	// same refusal, reported before any of it is allocated.
	if errors.Is(err, zstd.ErrWindowSizeExceeded) || errors.Is(err, zstd.ErrDecoderSizeExceeded) {
		return n, &FixtureTooLargeError{Path: l.path, Limit: l.limit}
	}
	return n, err
}

// newZstdReader opens a zstd decoder whose memory and window are bounded, so
// a hostile frame cannot make it allocate more than the fixture limit.
func newZstdReader(r io.Reader) (*zstd.Decoder, error) {
	limit := uint64(fixtureLimit())
	return zstd.NewReader(r,
		zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderMaxMemory(limit),
		zstd.WithDecoderMaxWindow(min(limit, maxZstdWindow)),
	)
}

// IsCompressed reports whether path names a compressed file. It decides how
// WriteFile stores content, which is the one place the name matters.
func IsCompressed(path string) bool {
	return strings.HasSuffix(path, GzipSuffix) || strings.HasSuffix(path, ZstdSuffix)
}

// TrimCompressionSuffix removes a .gz or .zst suffix from path, so a caller
// that only cares which fixture a file belongs to can ignore how it is stored.
func TrimCompressionSuffix(path string) string {
	path = strings.TrimSuffix(path, GzipSuffix)
	return strings.TrimSuffix(path, ZstdSuffix)
}

// ReadFile reads a golden file's content: transparently decompressing a gzip
// or zstd payload and normalizing line endings, so callers — Load, assertions,
// checksums, diffs — compare content rather than storage.
//
// A missing file is reported as os.ErrNotExist wrapped, so errors.Is keeps
// working and Assert can still offer to create it.
func ReadFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	switch detectCompression(raw) {
	case compressionGzip:
		return gunzip(path, raw)
	case compressionZstd:
		return gunzstd(path, raw)
	default:
		return NormalizeLineEndings(raw), nil
	}
}

// gunzip decompresses raw, validating the checksum gzip carries, and
// normalizes the result: decompressed fixture text goes through the same
// line-ending handling as an uncompressed one.
func gunzip(path string, raw []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decompressing %s: %w", path, err)
	}
	out, readErr := io.ReadAll(newLimitedReader(path, zr))
	closeErr := zr.Close()
	var tooLarge *FixtureTooLargeError
	if errors.As(readErr, &tooLarge) {
		return nil, readErr
	}
	if readErr != nil {
		return nil, fmt.Errorf("decompressing %s: %w", path, readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("decompressing %s: %w", path, closeErr)
	}
	return NormalizeLineEndings(out), nil
}

// gunzstd decompresses raw, which the caller has already identified as a
// Zstandard frame, and normalizes the result like gunzip does.
func gunzstd(path string, raw []byte) ([]byte, error) {
	zr, err := newZstdReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decompressing %s: %w", path, err)
	}
	defer zr.Close()

	out, err := io.ReadAll(newLimitedReader(path, zr))
	var tooLarge *FixtureTooLargeError
	if errors.As(err, &tooLarge) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("decompressing %s: %w", path, err)
	}
	return NormalizeLineEndings(out), nil
}

// decompressingReader wraps r for a fixture that is stored compressed, so a
// streaming diff can read it without holding the whole fixture in memory. The
// returned close function releases the decompressor and is always safe to
// call.
//
// Like ReadFile, it decides by the content's magic bytes, not by the name, so
// a gzipped fixture without a .gz suffix and a plain one with it read the same
// on both paths.
func decompressingReader(path string, r io.Reader) (io.Reader, func(), error) {
	br := bufio.NewReader(r)
	// A file shorter than the longest magic still peeks what it has.
	head, err := br.Peek(len(zstdMagic))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, fmt.Errorf("reading %s: %w", path, err)
	}
	switch detectCompression(head) {
	case compressionGzip:
		zr, err := gzip.NewReader(br)
		if err != nil {
			return nil, nil, fmt.Errorf("decompressing %s: %w", path, err)
		}
		return newLimitedReader(path, zr), func() { _ = zr.Close() }, nil
	case compressionZstd:
		zr, err := newZstdReader(br)
		if err != nil {
			return nil, nil, fmt.Errorf("decompressing %s: %w", path, err)
		}
		return newLimitedReader(path, zr), zr.Close, nil
	default:
		return br, func() {}, nil
	}
}

// WriteFile writes data to path, creating the directory if needed, storing it
// gzip- or zstd-compressed when the path asks for .gz or .zst and as plain
// bytes otherwise. The same content written to the same path produces the same
// bytes, so a compressed fixture that only decompresses does not churn in
// review.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}

	out, err := compress(path, data)
	if err != nil {
		return fmt.Errorf("compressing %s: %w", path, err)
	}

	if err := os.WriteFile(path, out, 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// compress returns the bytes WriteFile should store for path. Only the suffix
// is consulted, so a plain path is stored exactly as given.
func compress(path string, data []byte) ([]byte, error) {
	switch {
	case strings.HasSuffix(path, GzipSuffix):
		return gzipBytes(data)
	case strings.HasSuffix(path, ZstdSuffix):
		return zstdBytes(data)
	default:
		return data, nil
	}
}

// gzipBytes compresses data into a single deterministic gzip member: the
// writer stamps no modification time and no name, so two runs produce the
// same bytes.
func gzipBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// zstdBytes compresses data into a single Zstandard frame. Encoding is pinned
// to one goroutine at the default level, so the frame is reproducible rather
// than dependent on how much work the encoder happened to split up.
func zstdBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := zstd.NewWriter(&buf,
		zstd.WithEncoderLevel(zstd.SpeedDefault),
		zstd.WithEncoderConcurrency(1),
	)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// compressedTwinSuffixes are the storage forms Assert looks for when the plain
// fixture it was asked for does not exist.
var compressedTwinSuffixes = []string{GzipSuffix, ZstdSuffix}

// compressPath returns the path for a compressed fixture based on the codec.
// For "zstd" it returns the path with .zst suffix, for "gzip" it returns
// the path with .gz suffix.
func compressPath(path string, codec AutoCompressCodec) string {
	switch codec {
	case AutoCompressZstd:
		return path + ZstdSuffix
	case AutoCompressGzip:
		return path + GzipSuffix
	default:
		return path
	}
}
