package golden_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focustest"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// compressionFormats are the storage forms every test below runs against, so
// neither format can quietly lose a property the other one has.
var compressionFormats = []struct {
	suffix string
	magic  []byte
}{
	{suffix: golden.GzipSuffix, magic: []byte{0x1f, 0x8b}},
	{suffix: golden.ZstdSuffix, magic: []byte{0x28, 0xb5, 0x2f, 0xfd}},
}

func TestIsCompressed(t *testing.T) {
	t.Parallel()

	for path, want := range map[string]bool{
		"env.golden.json":      false,
		"env.golden.json.gz":   true,
		"env.golden.json.zst":  true,
		"env.golden.json.zstd": false,
		"gz":                   false,
		"zst":                  false,
		".gz":                  true,
		".zst":                 true,
	} {
		if got := golden.IsCompressed(path); got != want {
			t.Errorf("IsCompressed(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestTrimCompressionSuffix(t *testing.T) {
	t.Parallel()

	for path, want := range map[string]string{
		"env.golden.json":         "env.golden.json",
		"env.golden.json.gz":      "env.golden.json",
		"env.golden.json.zst":     "env.golden.json",
		"dir/env.golden.json":     "dir/env.golden.json",
		"dir/env.golden.json.zst": "dir/env.golden.json",
	} {
		if got := golden.TrimCompressionSuffix(path); got != want {
			t.Errorf("TrimCompressionSuffix(%q) = %q, want %q", path, got, want)
		}
	}
}

// TestSaveAndLoadRoundTripCompressed is the compact-repository promise: a
// compressed fixture is real compression on disk and an ordinary fixture in
// memory, whichever format compressed it.
func TestSaveAndLoadRoundTripCompressed(t *testing.T) {
	t.Parallel()

	for _, format := range compressionFormats {
		t.Run(format.suffix, func(t *testing.T) {
			t.Parallel()

			env := buildEnvelope(t, 100)
			dir := t.TempDir()
			path := filepath.Join(dir, "env.golden.json"+format.suffix)

			fixture, err := golden.Build(env, "TransactionEnvelope", "compressed", nil)
			if err != nil {
				t.Fatalf("Build() error = %v", err)
			}
			if err := golden.Save(path, fixture); err != nil {
				t.Fatalf("Save() error = %v", err)
			}

			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading %s: %v", path, err)
			}
			if !bytes.HasPrefix(raw, format.magic) {
				t.Fatalf("a %s fixture was not written as %s", format.suffix, format.suffix)
			}

			loaded, err := golden.Load(path)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if loaded.XDR != env || loaded.Type != "TransactionEnvelope" || loaded.Description != "compressed" {
				t.Errorf("compressed fixture did not round-trip: %+v", loaded)
			}
		})
	}
}

// TestLoadDetectsCompressionByContent covers the renamed file: compression is
// detected by magic bytes, not by the suffix, so fixtures survive a rename.
func TestLoadDetectsCompressionByContent(t *testing.T) {
	t.Parallel()

	for _, format := range compressionFormats {
		t.Run(format.suffix, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			compressed := filepath.Join(dir, "env.golden.json"+format.suffix)
			renamed := filepath.Join(dir, "renamed.txt")

			fixture, err := golden.Build(buildEnvelope(t, 100), "TransactionEnvelope", "", nil)
			if err != nil {
				t.Fatalf("Build() error = %v", err)
			}
			if err := golden.Save(compressed, fixture); err != nil {
				t.Fatalf("Save() error = %v", err)
			}
			raw, err := os.ReadFile(compressed)
			if err != nil {
				t.Fatalf("reading %s: %v", compressed, err)
			}
			if err := os.WriteFile(renamed, raw, 0o600); err != nil {
				t.Fatalf("writing %s: %v", renamed, err)
			}

			loaded, err := golden.Load(renamed)
			if err != nil {
				t.Fatalf("Load() of a compressed payload without its suffix: %v", err)
			}
			if loaded.XDR != fixture.XDR {
				t.Error("the stored XDR does not survive transparent decompression")
			}
		})
	}
}

// TestLoadReportsCorruptCompression keeps a truncated archive from being
// mistaken for a fixture that simply parses badly.
func TestLoadReportsCorruptCompression(t *testing.T) {
	t.Parallel()

	for _, format := range compressionFormats {
		t.Run(format.suffix, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "broken.golden.json"+format.suffix)
			// The real magic number followed by garbage: detected as
			// compressed, then rejected by the decompressor.
			body := append(append([]byte{}, format.magic...), []byte("not really compressed")...)
			if err := os.WriteFile(path, body, 0o600); err != nil {
				t.Fatalf("writing %s: %v", path, err)
			}

			if _, err := golden.Load(path); err == nil {
				t.Fatal("Load() accepted a corrupt compressed payload")
			} else if !strings.Contains(err.Error(), "decompressing") || !strings.Contains(err.Error(), path) {
				t.Errorf("error does not explain what failed and where: %v", err)
			}
		})
	}
}

// TestWriteFileCompressesOnlyWhenAsked pins the storage rule: bytes are
// stored as-is unless the path asks for compression.
func TestWriteFileCompressesOnlyWhenAsked(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	content := []byte("line one\nline two\n")

	plain := filepath.Join(dir, "plain.json")
	if err := golden.WriteFile(plain, content); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	got, err := os.ReadFile(plain)
	if err != nil {
		t.Fatalf("reading %s: %v", plain, err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("plain write altered the content: %q", got)
	}

	for _, format := range compressionFormats {
		compressed := filepath.Join(dir, "packed.json"+format.suffix)
		if err := golden.WriteFile(compressed, content); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		read, err := golden.ReadFile(compressed)
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if !bytes.Equal(read, content) {
			t.Errorf("compressed round-trip altered the content: %q", read)
		}
	}
}

// TestWriteFileReportsAnUnwritableDirectory keeps a silent write failure —
// a golden file that never landed — impossible.
func TestWriteFileReportsAnUnwritableDirectory(t *testing.T) {
	t.Parallel()

	// A regular file where the parent directory should be: MkdirAll fails.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("in the way"), 0o600); err != nil {
		t.Fatalf("writing %s: %v", blocker, err)
	}

	err := golden.WriteFile(filepath.Join(blocker, "sub", "env.golden.json"), []byte("{}"))
	if err == nil {
		t.Fatal("WriteFile() succeeded with a file in place of its directory")
	}
	if !strings.Contains(err.Error(), blocker) {
		t.Errorf("error does not name the blocking path: %v", err)
	}
}

// TestCompressionIsDeterministic matters because a fixture that only
// decompresses differently would churn in review.
func TestCompressionIsDeterministic(t *testing.T) {
	t.Parallel()

	for _, format := range compressionFormats {
		t.Run(format.suffix, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			content := []byte(`{"format":"focus/v1"}` + "\n")

			first := filepath.Join(dir, "a"+format.suffix)
			second := filepath.Join(dir, "b"+format.suffix)
			if err := golden.WriteFile(first, content); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			if err := golden.WriteFile(second, content); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}

			a, err := os.ReadFile(first)
			if err != nil {
				t.Fatalf("reading %s: %v", first, err)
			}
			b, err := os.ReadFile(second)
			if err != nil {
				t.Fatalf("reading %s: %v", second, err)
			}
			if !bytes.Equal(a, b) {
				t.Error("the same content compressed to different bytes")
			}
		})
	}
}

// TestCompressionShrinksLargeFixtures is the reason compression exists: a
// fixture stream too big for a reviewable diff still fits in the repository.
func TestCompressionShrinksLargeFixtures(t *testing.T) {
	t.Parallel()

	// Repetitive but realistic JSON: the shape a high-volume ledger close
	// meta fixture takes, where thousands of near-identical operands repeat.
	content := bytes.Repeat([]byte(`{"type":"payment","amount":"100.0000000","asset":"native"}`+"\n"), 4000)
	dir := t.TempDir()

	for _, format := range compressionFormats {
		path := filepath.Join(dir, "large.golden.json"+format.suffix)
		if err := golden.WriteFile(path, content); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := float64(fi.Size()) / float64(len(content)); got > 0.2 {
			t.Errorf("%s stored at %.0f%% of the original; expected under 20%%", format.suffix, got*100)
		}
	}
}

// TestRefreshKeepsCompressedFixturesCompressed keeps the storage form stable
// when only the decoded section is stale: refreshing must rewrite the fixture
// through the compressor rather than dumping plain JSON into a .gz or .zst.
func TestRefreshKeepsCompressedFixturesCompressed(t *testing.T) {
	t.Parallel()

	for _, format := range compressionFormats {
		t.Run(format.suffix, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "env.golden.json"+format.suffix)
			fixture, err := golden.Build(buildEnvelope(t, 100), "TransactionEnvelope", "", nil)
			if err != nil {
				t.Fatalf("Build() error = %v", err)
			}
			fixture.Decoded = json.RawMessage(`{"stale":true}`)
			if err := golden.Save(path, fixture); err != nil {
				t.Fatalf("Save() error = %v", err)
			}

			changed, err := golden.Refresh(path)
			if err != nil {
				t.Fatalf("Refresh() error = %v", err)
			}
			if !changed {
				t.Error("Refresh() reported no change for a stale fixture")
			}

			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading %s: %v", path, err)
			}
			if !bytes.HasPrefix(raw, format.magic) {
				t.Error("Refresh() wrote an uncompressed fixture over a compressed one")
			}

			refreshed, err := golden.Load(path)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if strings.Contains(string(refreshed.Decoded), "stale") {
				t.Errorf("the decoded section was not refreshed:\n%s", refreshed.Decoded)
			}
		})
	}
}

// TestAssertFindsCompressedTwin: a repository that compressed its fixtures must
// not have to reconfigure every assertion.
func TestAssertFindsCompressedTwin(t *testing.T) {
	t.Parallel()

	for _, format := range compressionFormats {
		t.Run(format.suffix, func(t *testing.T) {
			t.Parallel()

			env := buildEnvelope(t, 100)
			dir := t.TempDir()

			fixture, err := golden.Build(env, "TransactionEnvelope", "", nil)
			if err != nil {
				t.Fatalf("Build() error = %v", err)
			}
			if err := golden.Save(filepath.Join(dir, "env.golden.json"+format.suffix), fixture); err != nil {
				t.Fatalf("Save() error = %v", err)
			}

			tb := focustest.New()
			g := golden.New(tb, golden.WithDir(dir))
			if !g.Assert("env", env) {
				t.Errorf("Assert() did not find the compressed fixture:\n%s", tb.Output())
			}
		})
	}
}

// TestAssertFailureOnCompressedFixtureShowsDiff keeps the failure output the
// contract it is: even against a compressed fixture, the message names the
// changed field and the remedy.
func TestAssertFailureOnCompressedFixtureShowsDiff(t *testing.T) {
	t.Parallel()

	for _, format := range compressionFormats {
		t.Run(format.suffix, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			fixture, err := golden.Build(buildEnvelope(t, 100), "TransactionEnvelope", "", nil)
			if err != nil {
				t.Fatalf("Build() error = %v", err)
			}
			name := "env.golden.json" + format.suffix
			if err := golden.Save(filepath.Join(dir, name), fixture); err != nil {
				t.Fatalf("Save() error = %v", err)
			}

			tb := focustest.New()
			g := golden.New(tb, golden.WithDir(dir))
			if g.Assert("env", buildEnvelope(t, 200)) {
				t.Fatal("Assert() passed against a stale compressed golden file")
			}

			out := tb.Output()
			for _, want := range []string{"Body.PaymentOp.Amount", "is out of date", name} {
				if !strings.Contains(out, want) {
					t.Errorf("failure does not contain %q:\n%s", want, out)
				}
			}
		})
	}
}

// TestDecompressionBombFailsFast builds fixtures that expand far past a small
// limit and checks they are refused with the typed error instead of being
// read into memory, while one that fits still loads.
func TestDecompressionBombFailsFast(t *testing.T) {
	t.Setenv(golden.MaxFixtureBytesEnv, "65536")

	for _, format := range compressionFormats {
		t.Run(format.suffix, func(t *testing.T) {
			dir := t.TempDir()

			bomb := filepath.Join(dir, "bomb.golden.json"+format.suffix)
			if err := golden.WriteFile(bomb, bytes.Repeat([]byte{' '}, 8<<20)); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			if info, err := os.Stat(bomb); err != nil || info.Size() > 64<<10 {
				t.Fatalf("the bomb should be small on disk: %v, %v", info, err)
			}

			_, err := golden.ReadFile(bomb)
			if !errors.Is(err, golden.ErrFixtureTooLarge) {
				t.Fatalf("ReadFile() error = %v, want ErrFixtureTooLarge", err)
			}
			var tooLarge *golden.FixtureTooLargeError
			if !errors.As(err, &tooLarge) || tooLarge.Limit != 65536 || tooLarge.Path != bomb {
				t.Errorf("error = %#v, want the path and the 65536-byte limit", err)
			}
			if !strings.Contains(err.Error(), golden.MaxFixtureBytesEnv) {
				t.Errorf("message %q should say how to raise the limit", err)
			}

			fits := filepath.Join(dir, "fits.golden.json"+format.suffix)
			content := bytes.Repeat([]byte{'a'}, 65536)
			if err := golden.WriteFile(fits, content); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			got, err := golden.ReadFile(fits)
			if err != nil || len(got) != len(content) {
				t.Errorf("a fixture of exactly the limit: %d bytes, %v", len(got), err)
			}
		})
	}
}

// TestDecompressionLimitIgnoresABadOverride keeps a typo in the environment
// from turning the bound off.
func TestDecompressionLimitIgnoresABadOverride(t *testing.T) {
	for _, value := range []string{"", "lots", "-5", "0"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(golden.MaxFixtureBytesEnv, value)
			path := filepath.Join(t.TempDir(), "small.golden.json.gz")
			if err := golden.WriteFile(path, []byte("{}")); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			if _, err := golden.ReadFile(path); err != nil {
				t.Errorf("ReadFile() under %q: %v, want the default limit to apply", value, err)
			}
		})
	}
}
