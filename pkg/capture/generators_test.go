package capture_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

func TestMutateWithStrategyIsDeterministicAndStaysInItsLane(t *testing.T) {
	t.Parallel()
	payload := envelopeXDR(t)
	original, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}

	for _, strategy := range capture.MutationStrategies() {
		first, firstOps, err := capture.MutateWithStrategy(payload, 11, 4, strategy)
		if err != nil {
			t.Fatalf("%s: %v", strategy, err)
		}
		second, secondOps, err := capture.MutateWithStrategy(payload, 11, 4, strategy)
		if err != nil {
			t.Fatal(err)
		}
		if first != second || len(firstOps) != len(secondOps) {
			t.Errorf("%s: two runs with the same seed differ", strategy)
		}
		if first == payload {
			t.Errorf("%s: the payload was not changed", strategy)
		}
		if len(firstOps) != 4 {
			t.Errorf("%s: %d mutations reported, want 4", strategy, len(firstOps))
		}

		mutant, err := base64.StdEncoding.DecodeString(first)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range firstOps {
			switch strategy {
			case capture.StrategyMixed:
			case capture.StrategyLength, capture.StrategyDiscriminant:
				if m.Op != string(strategy) || m.Offset%4 != 0 {
					t.Errorf("%s: mutation %+v is not a word-aligned %s", strategy, m, strategy)
				}
			default:
				if m.Op != string(strategy) {
					t.Errorf("%s: mutation %+v is another kind", strategy, m)
				}
			}
		}
		if strategy == capture.StrategyLength {
			for _, m := range firstOps {
				if word := binary.BigEndian.Uint32(mutant[m.Offset:]); word < 0x7FFF0000 {
					t.Errorf("length: word %#x at %d is not an oversized length", word, m.Offset)
				}
			}
		}
		if strategy != capture.StrategyTruncate && strategy != capture.StrategyMixed && len(mutant) != len(original) {
			t.Errorf("%s: an in-place strategy changed the length", strategy)
		}
	}

	// Mixed is exactly Mutate.
	viaMutate, _, err := capture.Mutate(payload, 11, 4)
	if err != nil {
		t.Fatal(err)
	}
	viaStrategy, _, err := capture.MutateWithStrategy(payload, 11, 4, capture.StrategyMixed)
	if err != nil {
		t.Fatal(err)
	}
	if viaMutate != viaStrategy {
		t.Error("StrategyMixed is not the same as Mutate")
	}
}

func TestMutateWithStrategyRejectsBadInput(t *testing.T) {
	t.Parallel()
	if _, _, err := capture.MutateWithStrategy(envelopeXDR(t), 1, 1, "nope"); err == nil {
		t.Error("an unknown strategy was accepted")
	}
	short := base64.StdEncoding.EncodeToString([]byte{1, 2})
	if _, _, err := capture.MutateWithStrategy(short, 1, 1, capture.StrategyLength); err == nil {
		t.Error("a word strategy accepted a payload shorter than a word")
	}
	if _, err := capture.ParseMutationStrategy("discriminant"); err != nil {
		t.Errorf("ParseMutationStrategy: %v", err)
	}
}

func TestGenerateVerifyWorkflow(t *testing.T) {
	t.Parallel()
	opts := capture.VerifyWorkflowOptions{
		Paths:     []string{"testdata/", "it's here/"},
		Network:   "mainnet",
		Header:    []string{"Regenerate with:", "  focus gen ci"},
		Generator: "focus gen ci",
	}
	first, err := capture.GenerateVerifyWorkflow("github", opts)
	if err != nil {
		t.Fatalf("GenerateVerifyWorkflow: %v", err)
	}
	second, err := capture.GenerateVerifyWorkflow("github", opts)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Error("the same options rendered different workflows")
	}

	var doc map[string]any
	if err := yaml.Unmarshal(first, &doc); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, first)
	}
	src := string(first)
	for _, want := range []string{
		"cron: \"" + capture.DefaultVerifySchedule + "\"",
		"permissions:\n  contents: read",
		`focus verify testdata/ 'it'\''s here/' --network mainnet`,
		"persist-credentials: false",
		"# Regenerate with:",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("workflow does not contain %q:\n%s", want, src)
		}
	}
	for _, line := range strings.Split(src, "\n") {
		if _, ref, ok := strings.Cut(line, "uses: "); ok {
			if _, sha, _ := strings.Cut(ref, "@"); len(sha) < 40 || strings.HasPrefix(sha, "v") {
				t.Errorf("action %q is not pinned to a commit SHA", ref)
			}
		}
	}

	if got := capture.CIProviders(); len(got) != 1 || got[0] != "github" {
		t.Errorf("CIProviders() = %v", got)
	}
	for name, bad := range map[string]capture.VerifyWorkflowOptions{
		"schedule": {Schedule: "* * *"},
		"path":     {Paths: []string{"a\nb"}},
		"network":  {Network: "Test Net"},
		"version":  {FocusVersion: "main"},
		"header":   {Header: []string{"a\nb"}},
	} {
		if _, err := capture.GenerateVerifyWorkflow("github", bad); err == nil {
			t.Errorf("a bad %s was accepted", name)
		}
	}
	if _, err := capture.GenerateVerifyWorkflow("gitlab", opts); err == nil {
		t.Error("an unknown provider was accepted")
	}
}

func TestGenerateReplaySuite(t *testing.T) {
	t.Parallel()
	fixtures := []*capture.CaptureFixture{
		{Fixture: parsedFixture(t), FixturePath: "testdata/a.golden.json"},
		{Name: "b", Fixture: parsedFixture(t), FixturePath: "testdata/sub/b.golden.json"},
	}
	src, err := capture.GenerateReplaySuite(fixtures, capture.ReplaySuiteOptions{
		Package: "x_test", Require: true, Parallel: true, Header: []string{"hello"},
	})
	if err != nil {
		t.Fatalf("GenerateReplaySuite: %v", err)
	}
	parseGenerated(t, src)
	again, err := capture.GenerateReplaySuite(fixtures, capture.ReplaySuiteOptions{
		Package: "x_test", Require: true, Parallel: true, Header: []string{"hello"},
	})
	if err != nil || !bytes.Equal(src, again) {
		t.Errorf("not deterministic (err %v)", err)
	}
	for _, want := range []string{
		"// Code generated by focus gen test; DO NOT EDIT.\n// hello\n",
		`name:    "a"`, `name:    "b"`, "require.EqualAs", "t.Parallel()",
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("suite does not contain %q:\n%s", want, src)
		}
	}

	dup := []*capture.CaptureFixture{fixtures[0], {Name: "a", Fixture: parsedFixture(t), FixturePath: "x"}}
	if _, err := capture.GenerateReplaySuite(dup, capture.ReplaySuiteOptions{}); err == nil {
		t.Error("two rows with one name were accepted")
	}
	if _, err := capture.GenerateReplaySuite(nil, capture.ReplaySuiteOptions{}); err == nil {
		t.Error("an empty suite was accepted")
	}
	if _, err := capture.GenerateReplaySuite(fixtures, capture.ReplaySuiteOptions{Package: "not valid"}); err == nil {
		t.Error("an invalid package name was accepted")
	}
}
