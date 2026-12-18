package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestDoctorMinimumGoMatchesGoMod fails when go.mod moves without the check.
func TestDoctorMinimumGoMatchesGoMod(t *testing.T) {
	t.Parallel()

	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	var declared string
	for _, line := range strings.Split(string(mod), "\n") {
		if version, ok := strings.CutPrefix(line, "go "); ok {
			declared = "go" + strings.TrimSpace(version) + ".0"
		}
	}
	if minor, ok := goMinorVersion(declared); !ok || minor != minimumGoMinor {
		t.Errorf("go.mod declares %q but minimumGoMinor is %d", declared, minimumGoMinor)
	}

	help, _, err := run(t, "doctor", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Go 1." + strconv.Itoa(minimumGoMinor) + " or newer"; !strings.Contains(help, want) {
		t.Errorf("help does not say %q:\n%s", want, help)
	}
}

func TestDoctorDetectsLens(t *testing.T) {
	dir := t.TempDir()
	name := "lens"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	check := checkCompanionTools()[0]
	if !check.OK || check.Label != "Optional: lens" {
		t.Errorf("lens on PATH was not detected: %+v", check)
	}
}

// TestDoctorCacheCheckCreatesNothing covers a fresh directory, an existing
// cache and a blocked one.
func TestDoctorCacheCheckCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	check := checkCacheDirectory()
	if !check.OK || !strings.Contains(check.Detail, "will be created on first capture") {
		t.Errorf("empty directory: %+v", check)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("the check left files behind: %v %v", entries, err)
	}

	if err := os.MkdirAll(filepath.Join(".focus", "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if check = checkCacheDirectory(); !check.OK || !strings.Contains(check.Detail, "(writable)") {
		t.Errorf("existing cache: %+v", check)
	}

	t.Chdir(t.TempDir())
	if err := os.WriteFile(".focus", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if check = checkCacheDirectory(); check.OK {
		t.Errorf(".focus is a file, but the check passed: %+v", check)
	}
}
