package fuzz_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestYAMLAndTOMLCodecsDifferential(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		val  string
	}{
		{"simple", "AAAAAgAAAAA="},
		{"special_chars", "hello: world # not a comment\nline2"},
		{"quotes", `value with "quotes" and 'single'`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()

			yamlPath := filepath.Join(dir, "fixture.yaml")
			fix := &golden.Fixture{
				Type: "TransactionEnvelope",
				XDR:  tc.val,
			}
			if err := golden.Save(yamlPath, fix); err != nil {
				t.Fatalf("Save(yaml) error = %v", err)
			}
			yamlBytes, err := os.ReadFile(yamlPath)
			if err != nil {
				t.Fatalf("ReadFile(yaml) error = %v", err)
			}
			var yamlOut map[string]any
			if err := yaml.Unmarshal(yamlBytes, &yamlOut); err != nil {
				t.Fatalf("yaml.Unmarshal() error = %v\n%s", err, string(yamlBytes))
			}

			tomlPath := filepath.Join(dir, "fixture.toml")
			if err := golden.Save(tomlPath, fix); err != nil {
				t.Fatalf("Save(toml) error = %v", err)
			}
			tomlBytes, err := os.ReadFile(tomlPath)
			if err != nil {
				t.Fatalf("ReadFile(toml) error = %v", err)
			}
			var tomlOut map[string]any
			if err := toml.Unmarshal(tomlBytes, &tomlOut); err != nil {
				t.Fatalf("toml.Unmarshal() error = %v\n%s", err, string(tomlBytes))
			}
		})
	}
}

func FuzzYAMLCodecDifferential(f *testing.F) {
	f.Add("TransactionEnvelope", "AAAAAgAAAAA=")
	f.Add("LedgerEntry", `line1\n"line2"`)
	f.Fuzz(func(t *testing.T, typ, xdrVal string) {
		if typ == "" {
			return
		}
		dir := t.TempDir()
		p := filepath.Join(dir, "fuzz.yaml")
		if err := golden.Save(p, &golden.Fixture{Type: typ, XDR: xdrVal}); err != nil {
			return
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		var out map[string]any
		if err := yaml.Unmarshal(raw, &out); err != nil {
			t.Fatalf("yaml.Unmarshal() error = %v\n%s", err, string(raw))
		}
	})
}
