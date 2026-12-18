package cli

import (
	"os"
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
