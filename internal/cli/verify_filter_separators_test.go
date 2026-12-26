package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFilterMatchesWindowsPaths checks that a --filter pattern and the path
// it is matched against may both use Windows separators, on every platform.
//
// The paths are written with backslashes on purpose rather than built with
// filepath.Join, so the test exercises the separator normalisation instead of
// whatever separator the host happens to use.
func TestFilterMatchesWindowsPaths(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		pattern string
		path    string
		want    bool
	}{
		{
			name:    "backslash pattern and backslash path",
			pattern: `testdata\soroban\*.golden.json`,
			path:    `testdata\soroban\envelope.golden.json`,
			want:    true,
		},
		{
			name:    "backslash pattern and slash path",
			pattern: `testdata\soroban\*.golden.json`,
			path:    "testdata/soroban/envelope.golden.json",
			want:    true,
		},
		{
			name:    "slash pattern and backslash path",
			pattern: "testdata/soroban/*.golden.json",
			path:    `testdata\soroban\envelope.golden.json`,
			want:    true,
		},
		{
			name:    "a base-name glob sees through backslash directories",
			pattern: "envelope*",
			path:    `testdata\soroban\envelope.golden.json`,
			want:    true,
		},
		{
			name:    "a one-level glob does not cross a separator",
			pattern: `testdata\*.golden.json`,
			path:    `testdata\soroban\envelope.golden.json`,
			want:    false,
		},
		{
			name:    "a double star crosses backslash directories",
			pattern: `testdata\**\*.golden.json`,
			path:    `testdata\soroban\records\envelope.golden.json`,
			want:    true,
		},
		{
			name:    "a double star matches no intermediate directory",
			pattern: `testdata\**\*.golden.json`,
			path:    `testdata\envelope.golden.json`,
			want:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			filter, err := parseFilter(tc.pattern)
			if err != nil {
				t.Fatalf("parseFilter(%q): %v", tc.pattern, err)
			}
			if got := filter.matches(tc.path, nil); got != tc.want {
				t.Errorf("matches(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
			}
		})
	}
}

func TestParseFilterNormalizesBackslashes(t *testing.T) {
	t.Parallel()

	filter, err := parseFilter(`testdata\soroban\*.golden.json`)
	if err != nil {
		t.Fatalf("parseFilter: %v", err)
	}
	if filter.pattern != "testdata/soroban/*.golden.json" {
		t.Errorf("pattern = %q, want the slash-separated form", filter.pattern)
	}
}

func TestMatchGlobDoubleStar(t *testing.T) {
	t.Parallel()

	tests := []struct {
		pattern string
		name    string
		want    bool
	}{
		{pattern: "**/*.golden.json", name: "a/b/c.golden.json", want: true},
		{pattern: "**/*.golden.json", name: "c.golden.json", want: true},
		{pattern: "testdata/**/c.golden.json", name: "testdata/a/b/c.golden.json", want: true},
		{pattern: "testdata/*/c.golden.json", name: "testdata/a/b/c.golden.json", want: false},
		{pattern: "testdata/*/c.golden.json", name: "testdata/a/c.golden.json", want: true},
	}

	for _, tc := range tests {
		if got := matchGlob(tc.pattern, tc.name); got != tc.want {
			t.Errorf("matchGlob(%q, %q) = %v, want %v", tc.pattern, tc.name, got, tc.want)
		}
	}
}

// TestGlobFixturesNormalizesBackslashPatterns checks that a pattern argument
// written with Windows separators collects the same fixtures on every
// platform.
func TestGlobFixturesNormalizesBackslashPatterns(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	nested := filepath.Join(dir, "soroban", "records")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("creating the fixture directory: %v", err)
	}
	want := filepath.Join(nested, "envelope.golden.json")
	if err := os.WriteFile(want, []byte("{}"), 0o600); err != nil {
		t.Fatalf("writing the fixture: %v", err)
	}

	backslashDir := strings.ReplaceAll(filepath.ToSlash(dir), "/", `\`)

	for _, pattern := range []string{
		backslashDir + `\**\*.golden.json`,
		backslashDir + `\soroban\records\*.golden.json`,
	} {
		got, err := globFixtures(pattern)
		if err != nil {
			t.Fatalf("globFixtures(%q): %v", pattern, err)
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("globFixtures(%q) = %v, want [%s]", pattern, got, want)
		}
	}
}
