package golden

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// MaxDecompressedFixtureBytes bounds how large a compressed fixture may expand
// to. ReadFile refuses anything larger, so a crafted gzip or zstd frame cannot
// turn a load into an unbounded allocation.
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
	switch {
	case bytes.HasPrefix(raw, gzipMagic):
		return gunzip(path, raw)
	case bytes.HasPrefix(raw, zstdMagic):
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
	out, readErr := readDecompressed(path, zr)
	closeErr := zr.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, fmt.Errorf("decompressing %s: %w", path, closeErr)
	}
	return out, nil
}

// gunzstd decompresses raw, which the caller has already identified as a
// Zstandard frame, and normalizes the result like gunzip does.
func gunzstd(path string, raw []byte) ([]byte, error) {
	zr, err := zstd.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decompressing %s: %w", path, err)
	}
	defer zr.Close()

	return readDecompressed(path, zr)
}

// readDecompressed reads a decompressor's output up to the size limit, so a
// decompression bomb is an error rather than an out-of-memory crash. One byte
// beyond the limit is read to tell "exactly at the limit" from "over it".
func readDecompressed(path string, r io.Reader) ([]byte, error) {
	out, err := io.ReadAll(io.LimitReader(r, MaxDecompressedFixtureBytes+1))
	if err != nil {
		return nil, fmt.Errorf("decompressing %s: %w", path, err)
	}
	if int64(len(out)) > MaxDecompressedFixtureBytes {
		return nil, fmt.Errorf("decompressing %s: fixture exceeds the %d byte limit", path, MaxDecompressedFixtureBytes)
	}
	return NormalizeLineEndings(out), nil
}

// decompressingReader wraps r for a fixture that is stored compressed, so a
// streaming diff can read it without holding the whole fixture in memory. The
// returned close function releases the decompressor and always safe to call.
func decompressingReader(path string, r io.Reader) (io.Reader, func(), error) {
	switch {
	case strings.HasSuffix(path, GzipSuffix):
		zr, err := gzip.NewReader(r)
		if err != nil {
			return nil, nil, fmt.Errorf("decompressing %s: %w", path, err)
		}
		return zr, func() { _ = zr.Close() }, nil
	case strings.HasSuffix(path, ZstdSuffix):
		zr, err := zstd.NewReader(r)
		if err != nil {
			return nil, nil, fmt.Errorf("decompressing %s: %w", path, err)
		}
		return zr, zr.Close, nil
	default:
		return r, func() {}, nil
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
