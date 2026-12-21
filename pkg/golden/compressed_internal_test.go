package golden

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

// TestReadersAgreeOnEveryNameAndContent pins the two ways a fixture is read,
// ReadFile and the streaming diff's decompressingReader, to the same answer
// for every pairing of what a file is called and what it holds.
func TestReadersAgreeOnEveryNameAndContent(t *testing.T) {
	t.Parallel()

	text := []byte("{\n  \"format\": \"1\"\n}\n")
	gz, err := gzipBytes(text)
	if err != nil {
		t.Fatalf("gzipBytes() error = %v", err)
	}
	zst, err := zstdBytes(text)
	if err != nil {
		t.Fatalf("zstdBytes() error = %v", err)
	}

	tests := []struct {
		name    string
		path    string
		content []byte
	}{
		{name: "plain name, plain content", path: "x.golden.json", content: text},
		{name: "plain name, gzip content", path: "x.golden.json", content: gz},
		{name: "plain name, zstd content", path: "x.golden.json", content: zst},
		{name: "gz name, plain content", path: "x.golden.json.gz", content: text},
		{name: "gz name, gzip content", path: "x.golden.json.gz", content: gz},
		{name: "zst name, plain content", path: "x.golden.json.zst", content: text},
		{name: "zst name, zstd content", path: "x.golden.json.zst", content: zst},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path := t.TempDir() + "/" + tc.path
			if err := writeRaw(path, tc.content); err != nil {
				t.Fatal(err)
			}
			whole, err := ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile() error = %v", err)
			}

			r, closeFn, err := decompressingReader(path, bytes.NewReader(tc.content))
			if err != nil {
				t.Fatalf("decompressingReader() error = %v", err)
			}
			defer closeFn()
			streamed, err := io.ReadAll(r)
			if err != nil {
				t.Fatalf("reading the stream: %v", err)
			}

			if !bytes.Equal(whole, text) || !bytes.Equal(streamed, text) {
				t.Errorf("ReadFile = %q, stream = %q, want both %q", whole, streamed, text)
			}
		})
	}
}

// TestStreamDiffReadsAMislabelledGzipFixture is the reported symptom: a
// gzipped fixture without .gz used to feed compressed bytes to the line diff.
func TestStreamDiffReadsAMislabelledGzipFixture(t *testing.T) {
	t.Parallel()

	stored := []byte("{\n  \"xdr\": \"AAAA\"\n}\n")
	fresh := []byte("{\n  \"xdr\": \"BBBB\"\n}\n")
	gz, err := gzipBytes(stored)
	if err != nil {
		t.Fatalf("gzipBytes() error = %v", err)
	}

	r, closeFn, err := decompressingReader("envelope.golden.json", bytes.NewReader(gz))
	if err != nil {
		t.Fatalf("decompressingReader() error = %v", err)
	}
	defer closeFn()

	var out bytes.Buffer
	differed, err := StreamDiff(r, bytes.NewReader(fresh), &out, DefaultMaxStreamDifferences)
	if err != nil {
		t.Fatalf("StreamDiff() error = %v", err)
	}
	if !differed || !strings.Contains(out.String(), "AAAA") || !strings.Contains(out.String(), "BBBB") {
		t.Errorf("want a readable diff of AAAA against BBBB, got:\n%s", out.String())
	}
}

// TestStreamingReaderStopsAtTheLimit covers the streaming path's share of the
// decompression bound.
func TestStreamingReaderStopsAtTheLimit(t *testing.T) {
	t.Setenv(MaxFixtureBytesEnv, "1024")

	gz, err := gzipBytes(bytes.Repeat([]byte("a"), 4096))
	if err != nil {
		t.Fatalf("gzipBytes() error = %v", err)
	}
	r, closeFn, err := decompressingReader("bomb.golden.json.gz", bytes.NewReader(gz))
	if err != nil {
		t.Fatalf("decompressingReader() error = %v", err)
	}
	defer closeFn()

	n, err := io.Copy(io.Discard, r)
	if err == nil || !strings.Contains(err.Error(), "expands past 1024 bytes") {
		t.Errorf("err = %v, want the limit error", err)
	}
	if n > 1024 {
		t.Errorf("read %d bytes, want at most the 1024-byte limit", n)
	}
}

func writeRaw(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}
