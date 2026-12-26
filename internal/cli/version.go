package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
)

// Version is the build version. A release can set it with
// -ldflags "-X github.com/stellar-optics/stellar-focus/internal/cli.Version=v1.2.3";
// left at "dev", the version is read from the binary's build information
// instead, which `go install ...@vX.Y.Z` and a plain `go build` in a git
// checkout both fill in.
var Version = "dev"

// Commit is an optional VCS revision injected at build time via
// -ldflags "-X ...cli.Commit=abc1234"; left empty, it is read from the
// binary's build information.
var Commit string

// lensModule is the module focus delegates decoding and diff rendering to.
// Its version is reported because two lens versions can render the same
// fixture differently.
const lensModule = "github.com/stellar-optics/stellar-xdr-lens"

// readBuildInfo is debug.ReadBuildInfo, a variable so tests can stub the
// build information a released binary would carry.
var readBuildInfo = debug.ReadBuildInfo

// VersionInfo describes the running binary. Its JSON keys are stable:
// tooling may rely on every key being present, empty when unknown.
type VersionInfo struct {
	// Version is the focus version: the ldflags value, else the module
	// version from build info, else "dev".
	Version string `json:"version"`
	// Commit is the VCS revision the binary was built from, shortened to
	// twelve characters.
	Commit string `json:"commit"`
	// Modified reports that the working tree had uncommitted changes.
	Modified bool `json:"modified"`
	// Go is the toolchain version that built the binary.
	Go string `json:"go"`
	// Lens is the stellar-xdr-lens module version compiled in.
	Lens string `json:"lens"`
}

// buildVersion resolves the version of the running binary.
func buildVersion() VersionInfo {
	info := VersionInfo{Version: Version, Commit: Commit, Go: runtime.Version()}
	bi, ok := readBuildInfo()
	if !ok || bi == nil {
		return info
	}
	if bi.GoVersion != "" {
		info.Go = bi.GoVersion
	}
	if info.Version == "dev" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		info.Version = bi.Main.Version
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if info.Commit == "" {
				info.Commit = s.Value
				if len(info.Commit) > 12 {
					info.Commit = info.Commit[:12]
				}
			}
		case "vcs.modified":
			info.Modified = s.Value == "true"
		}
	}
	for _, dep := range bi.Deps {
		if dep.Path != lensModule {
			continue
		}
		info.Lens = dep.Version
		if dep.Replace != nil {
			info.Lens = dep.Replace.Version
			if info.Lens == "" {
				info.Lens = "replaced by " + dep.Replace.Path
			}
		}
		break
	}
	return info
}

// String renders the one-line form `focus version` and `focus doctor` print:
// focus v0.1.0 (commit abc123def456, go1.25.3, lens v0.2.1).
func (v VersionInfo) String() string {
	var parts []string
	if v.Commit != "" {
		commit := "commit " + v.Commit
		if v.Modified {
			commit += ", modified"
		}
		parts = append(parts, commit)
	}
	parts = append(parts, v.Go)
	lens := v.Lens
	if lens == "" {
		lens = "unknown"
	}
	parts = append(parts, "lens "+lens)
	return fmt.Sprintf("focus %s (%s)", v.Version, strings.Join(parts, ", "))
}

func newVersionCmd(stdout io.Writer) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the focus version",
		Long: `Print the focus version, the commit it was built from, the Go toolchain
and the stellar-xdr-lens version compiled in.

The lens version matters when comparing golden diffs: focus renders decoded
fixtures and failure messages through lens, so two lens versions can show
different output for the same fixture. Include this line in bug reports.

--json prints the same information with stable keys: version, commit,
modified, go and lens.`,
		Example: `  focus version
  focus version --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			info := buildVersion()
			if asJSON {
				enc := json.NewEncoder(stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(info)
			}
			_, err := fmt.Fprintln(stdout, info)
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the version as JSON")
	return cmd
}
