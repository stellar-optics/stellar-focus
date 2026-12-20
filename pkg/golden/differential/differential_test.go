package golden_test

// This file checks the hand-written YAML and TOML codecs in serializer.go
// and toml_serializer.go against reference implementations: gopkg.in/yaml.v3
// and github.com/BurntSushi/toml. Both are imported only here, in a _test.go
// file, so they never reach pkg/golden's build dependencies; see
// TestLibraryStaysDependencyLight in deps_test.go, which checks that with
// `go list -deps` rather than by reading source, so it would catch an import
// that leaked into non-test code.
//
// The two hand-written parsers exist because the package stays
// dependency-light at runtime (see CONTRIBUTING.md), not because a reference
// implementation was unavailable. That tradeoff only holds if the
// hand-written side actually agrees with a reference parser on what a
// fixture's bytes mean, which is what the tests below check.

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// hasDisallowedControlChar reports whether s contains a control character
// outside tab and newline, which the fixture format's own NormalizeWhitespace
// does not promise to carry through a YAML or TOML document.
func hasDisallowedControlChar(s string) bool {
	for _, r := range s {
		if r == '\t' || r == '\n' {
			continue
		}
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// yamlDescriptionRoundTrips marshals a fixture carrying want as its
// Description, then checks that both the package's own parser and the
// reference YAML parser read the same string back out of the "description"
// key.
func yamlDescriptionRoundTrips(t *testing.T, want string) {
	t.Helper()

	fixture := &golden.Fixture{
		Format: golden.FormatVersion,
		Type:   "T",
		XDR:    "AAAA",
	}
	if want != "" {
		fixture.Description = want
	}

	serializer, err := golden.SerializerFor(golden.YAML)
	if err != nil {
		t.Fatalf("SerializerFor(YAML) error = %v", err)
	}
	data, err := serializer.Marshal(fixture)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	got, err := serializer.Unmarshal(data)
	if err != nil {
		t.Fatalf("Unmarshal() error = %v on:\n%s", err, data)
	}
	if got.Description != want {
		t.Errorf("own parser read description %q, want %q, from:\n%s", got.Description, want, data)
	}

	var ref map[string]any
	if err := yaml.Unmarshal(data, &ref); err != nil {
		if want == "" {
			return
		}
		t.Fatalf("reference yaml.Unmarshal() error = %v on:\n%s", err, data)
	}
	refDescription, _ := ref["description"].(string)
	if want == "" {
		if _, ok := ref["description"]; ok {
			t.Errorf("reference parser found a description key for an empty value, from:\n%s", data)
		}
		return
	}
	if refDescription != want {
		t.Errorf("reference parser read description %q, want %q, from:\n%s", refDescription, want, data)
	}
}

// tomlDescriptionRoundTrips is yamlDescriptionRoundTrips for the TOML codec.
func tomlDescriptionRoundTrips(t *testing.T, want string) {
	t.Helper()

	fixture := &golden.Fixture{
		Format: golden.FormatVersion,
		Type:   "T",
		XDR:    "AAAA",
	}
	if want != "" {
		fixture.Description = want
	}

	serializer, err := golden.SerializerFor(golden.TOML)
	if err != nil {
		t.Fatalf("SerializerFor(TOML) error = %v", err)
	}
	data, err := serializer.Marshal(fixture)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	got, err := serializer.Unmarshal(data)
	if err != nil {
		t.Fatalf("Unmarshal() error = %v on:\n%s", err, data)
	}
	if got.Description != want {
		t.Errorf("own parser read description %q, want %q, from:\n%s", got.Description, want, data)
	}

	var ref map[string]any
	if _, err := toml.Decode(string(data), &ref); err != nil {
		if want == "" {
			return
		}
		t.Fatalf("reference toml.Decode() error = %v on:\n%s", err, data)
	}
	refDescription, _ := ref["description"].(string)
	if want == "" {
		if _, ok := ref["description"]; ok {
			t.Errorf("reference parser found a description key for an empty value, from:\n%s", data)
		}
		return
	}
	if refDescription != want {
		t.Errorf("reference parser read description %q, want %q, from:\n%s", refDescription, want, data)
	}
}

// TestYAMLDescriptionMatchesReference checks a table of strings known to be
// awkward for a hand-written YAML writer: quoting characters, YAML
// indicators, reserved words, leading/trailing space, and a value that
// looks like a different scalar type.
func TestYAMLDescriptionMatchesReference(t *testing.T) {
	t.Parallel()
	for _, want := range differentialStrings {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			yamlDescriptionRoundTrips(t, want)
		})
	}
}

// TestTOMLDescriptionMatchesReference is TestYAMLDescriptionMatchesReference
// for the TOML codec.
func TestTOMLDescriptionMatchesReference(t *testing.T) {
	t.Parallel()
	for _, want := range differentialStrings {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			tomlDescriptionRoundTrips(t, want)
		})
	}
}

// differentialStrings are the table both TestYAML... and TestTOML... run
// over, and the seed corpus for the fuzz targets below.
var differentialStrings = []string{
	"plain text",
	"58002",
	"true", "false", "null", "yes", "no", "~",
	"a: b",
	"a # b",
	"- dash leader",
	"[bracket]",
	"{brace}",
	"it's got an apostrophe",
	`a "quoted" word`,
	"back\\slash",
	" leading space",
	"trailing space ",
	"",
	"multi\nline",
	"tab\ttab",
	"unicode: héllo wörld 日本語",
	"emoji: 🎉",
	"1.5",
	"-7",
	"+7",
	".inf",
	".nan",
	"a,b,c",
	"a&b",
	"a*b",
	"a|b",
	"a>b",
	"a%b",
	"a@b",
	"a`b",
	"a!b",
}

// FuzzYAMLDescriptionMatchesReference fuzzes the Description field and
// checks that the package's own YAML parser and gopkg.in/yaml.v3 agree on
// what the package's own writer produced.
func FuzzYAMLDescriptionMatchesReference(f *testing.F) {
	for _, s := range differentialStrings {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		// A value that does not round-trip through NormalizeWhitespace (a
		// carriage return, or a line consisting only of trailing
		// whitespace) is not a case the writer promises to handle; see
		// NormalizeWhitespace's own docs. Skip rather than fail on it.
		if strings.ContainsRune(s, '\r') || hasDisallowedControlChar(s) || !utf8.ValidString(s) {
			t.Skip("not a value the fixture format promises to preserve")
		}
		yamlDescriptionRoundTrips(t, s)
	})
}

// FuzzTOMLDescriptionMatchesReference is
// FuzzYAMLDescriptionMatchesReference for the TOML codec.
func FuzzTOMLDescriptionMatchesReference(f *testing.F) {
	for _, s := range differentialStrings {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if strings.ContainsRune(s, '\r') || hasDisallowedControlChar(s) || !utf8.ValidString(s) {
			t.Skip("not a value the fixture format promises to preserve")
		}
		tomlDescriptionRoundTrips(t, s)
	})
}
