package cli

// The doctor command: check that the local environment can run focus.
//
// A contributor whose first run fails should be told which piece is wrong —
// the toolchain, the endpoint, the cache directory, a missing companion
// binary — rather than left to infer it from a stack trace. The checks leave
// nothing behind in the working directory.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/stellar/go-stellar-sdk/clients/rpcclient"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// minimumGoMinor is the oldest Go release focus supports: 1.25, the version
// go.mod declares. A test fails if the two drift apart.
const minimumGoMinor = 25

// doctorCheck is the outcome of one check.
type doctorCheck struct {
	// OK is whether the check passed.
	OK bool
	// Label names the check, e.g. "Go Runtime".
	Label string
	// Detail says what was found.
	Detail string
	// Optional marks a check that warns but does not fail the run.
	Optional bool
}

// newDoctorCmd returns the cobra command for `focus doctor`.
func newDoctorCmd(cfg *config, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Validate the local development environment and CLI dependencies",
		Long: fmt.Sprintf(`Check that the local environment can capture and verify fixtures.

The checks are:

  - Go Runtime: this binary was built with Go 1.%d or newer.
  - Soroban RPC: getHealth reports healthy and getNetwork reports the
    passphrase of --network (or --passphrase). The retained ledger range is
    shown.
  - Horizon: the root resource reports the same passphrase, and supports the
    protocol the network is running.
  - Cache Directory: .focus/cache is writable, or can be created. Nothing is
    created by this check.
  - Companion tools: lens (from stellar-xdr-lens), the stellar CLI and the gh
    CLI are on PATH. These are optional.

The first line is the same one focus version prints, so a pasted doctor
report says which focus and lens versions it came from.

Exit status is 0 when every required check passes and 1 when one fails.`, minimumGoMinor),
		Example: `  focus doctor
  focus doctor --network mainnet
  focus doctor --rpc-url http://localhost:8000/rpc`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(stdout, "%s\n\n", buildVersion())
			checks := []doctorCheck{
				checkGoRuntime(),
				checkRPCEndpoint(cmd.Context(), cfg),
				checkHorizonEndpoint(cmd.Context(), cfg),
				checkCacheDirectory(),
			}
			checks = append(checks, checkCompanionTools()...)

			var failed int
			for _, check := range checks {
				mark := "[✓]"
				switch {
				case check.OK:
				case check.Optional:
					mark = "[!]"
				default:
					mark = "[✗]"
					failed++
				}
				fmt.Fprintf(stdout, "%s %s: %s\n", mark, check.Label, check.Detail)
			}

			passed := len(checks) - failed
			fmt.Fprintf(stdout, "\n%d checks passed, %d failed\n", passed, failed)
			if failed > 0 {
				return failureErrorf("%d check(s) failed", failed)
			}
			return nil
		},
	}
}

// checkGoRuntime reports the Go version this binary was built with.
//
// The version is read from the runtime rather than by running `go version`,
// so doctor still works when the toolchain is not on PATH — which is one of
// the things it is meant to diagnose.
func checkGoRuntime() doctorCheck {
	version := runtime.Version()
	check := doctorCheck{Label: "Go Runtime", Detail: fmt.Sprintf("%s %s/%s", version, runtime.GOOS, runtime.GOARCH)}

	minor, ok := goMinorVersion(version)
	if !ok {
		check.Detail += " (could not parse the version)"
		return check
	}
	if minor < minimumGoMinor {
		check.Detail += fmt.Sprintf(" (need Go 1.%d or newer)", minimumGoMinor)
		return check
	}
	check.OK = true
	return check
}

// goMinorVersion extracts the minor number from a Go version string such as
// "go1.22.5" or "go1.25.0".
func goMinorVersion(version string) (int, bool) {
	version = strings.TrimPrefix(version, "go")
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return 0, false
	}
	if major, err := strconv.Atoi(parts[0]); err != nil || major < 1 {
		return 0, false
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, false
	}
	return minor, true
}

// checkRPCEndpoint reports whether the Soroban RPC endpoint is healthy and
// serves the expected network.
func checkRPCEndpoint(ctx context.Context, cfg *config) doctorCheck {
	override := ""
	if cfg.source() == sourceRPC {
		override = cfg.rpcURL()
	}
	endpoint, err := capture.ResolveEndpoint(cfg.network(), override)
	if err != nil {
		return doctorCheck{Label: "Soroban RPC", Detail: err.Error()}
	}
	return probeRPC(ctx, endpoint, expectedPassphrase(cfg), probeTimeout(cfg))
}

// checkHorizonEndpoint reports whether the Horizon endpoint serves the
// expected network.
func checkHorizonEndpoint(ctx context.Context, cfg *config) doctorCheck {
	override := ""
	if cfg.source() == sourceHorizon {
		override = cfg.rpcURL()
	}
	endpoint, err := capture.ResolveHorizonEndpoint(cfg.network(), override)
	if err != nil {
		return doctorCheck{Label: "Horizon", Detail: err.Error()}
	}
	return probeHorizon(ctx, endpoint, expectedPassphrase(cfg), probeTimeout(cfg))
}

// expectedPassphrase is what an endpoint should report: --passphrase, else
// that of --network, else empty for a network focus cannot name.
func expectedPassphrase(cfg *config) string {
	return cmp.Or(cfg.passphrase(), golden.PassphraseFor(cfg.network()))
}

func probeTimeout(cfg *config) time.Duration {
	if timeout := cfg.timeout(); timeout > 0 {
		return timeout
	}
	return 10 * time.Second
}

// probeRPC asks an endpoint for getHealth and getNetwork with the client the
// capture path uses, so anything that is not Soroban RPC fails.
//
// The request goes through the default transport, so TLS certificate
// verification and proxy settings are exactly the ones a capture and a
// verify would use.
func probeRPC(ctx context.Context, endpoint, passphrase string, timeout time.Duration) doctorCheck {
	fail := func(format string, args ...any) doctorCheck {
		return doctorCheck{Label: "Soroban RPC", Detail: endpoint + " " + fmt.Sprintf(format, args...)}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := rpcclient.NewClient(endpoint, &http.Client{Timeout: timeout})
	//nolint:errcheck // nothing useful to do if closing a probe client fails.
	defer client.Close()

	start := time.Now()
	health, err := client.GetHealth(ctx)
	if err != nil {
		return fail("getHealth failed: %v", err)
	}
	latency := time.Since(start).Round(time.Millisecond)
	if health.Status != "healthy" {
		return fail("is not healthy: status %q", health.Status)
	}
	net, err := client.GetNetwork(ctx)
	if err != nil {
		return fail("getNetwork failed: %v", err)
	}
	if net.Passphrase == "" {
		return fail("reported no network passphrase")
	}
	if passphrase != "" && net.Passphrase != passphrase {
		return fail("serves the wrong network: passphrase %q, expected %q", net.Passphrase, passphrase)
	}
	return doctorCheck{Label: "Soroban RPC", OK: true, Detail: fmt.Sprintf(
		"%s (latency: %s, healthy, latest ledger %d, retains from ledger %d, passphrase %q)",
		endpoint, latency, health.LatestLedger, health.OldestLedger, net.Passphrase)}
}

// probeHorizon reads Horizon's root resource.
func probeHorizon(ctx context.Context, endpoint, passphrase string, timeout time.Duration) doctorCheck {
	fail := func(format string, args ...any) doctorCheck {
		return doctorCheck{Label: "Horizon", Detail: endpoint + " " + fmt.Sprintf(format, args...)}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fail("is not a usable URL: %v", err)
	}
	client := &http.Client{Timeout: timeout}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return fail("unreachable: %v", err)
	}
	defer resp.Body.Close()
	latency := time.Since(start).Round(time.Millisecond)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fail("answered HTTP %s", resp.Status)
	}

	var root struct {
		Passphrase string `json:"network_passphrase"`
		Supported  int    `json:"core_supported_protocol_version"`
		Current    int    `json:"current_protocol_version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&root); err != nil || root.Passphrase == "" {
		return fail("is not a Horizon root resource (no network_passphrase)")
	}
	if passphrase != "" && root.Passphrase != passphrase {
		return fail("serves the wrong network: passphrase %q, expected %q", root.Passphrase, passphrase)
	}
	if root.Current > root.Supported {
		return fail("is behind the network: it runs protocol %d, its core supports %d", root.Current, root.Supported)
	}
	return doctorCheck{Label: "Horizon", OK: true, Detail: fmt.Sprintf(
		"%s (latency: %s, protocol %d, core supports %d, passphrase %q)",
		endpoint, latency, root.Current, root.Supported, root.Passphrase)}
}

// checkCacheDirectory reports whether .focus/cache can be written, without
// creating it.
//
// It lives in the working directory, beside the verify cache, so a project
// keeps its local artifacts together rather than scattering them under the
// home directory.
func checkCacheDirectory() doctorCheck {
	cacheDir := filepath.FromSlash(capture.DefaultCacheDir)
	fail := func(err error) doctorCheck {
		return doctorCheck{Label: "Cache Directory", Detail: fmt.Sprintf("%s is not writable: %v", absolutePath(cacheDir), err)}
	}

	// Probe the nearest ancestor that exists, which is where creating the
	// cache would first need to write.
	existing := cacheDir
	for {
		info, err := os.Stat(existing)
		if err == nil {
			if !info.IsDir() {
				return fail(fmt.Errorf("%s is not a directory", existing))
			}
			break
		}
		if !errors.Is(err, fs.ErrNotExist) || existing == filepath.Dir(existing) {
			return fail(err)
		}
		existing = filepath.Dir(existing)
	}

	probe, err := os.CreateTemp(existing, ".doctor-*")
	if err != nil {
		return fail(err)
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())

	state := " (writable)"
	if existing != cacheDir {
		state = " (will be created on first capture)"
	}
	return doctorCheck{Label: "Cache Directory", Detail: absolutePath(cacheDir) + state, OK: true}
}

// checkCompanionTools reports the optional tools that improve the CLI.
func checkCompanionTools() []doctorCheck {
	return []doctorCheck{
		optionalTool("lens", "explaining XDR; built from stellar-xdr-lens"),
		optionalTool("stellar", "the official Stellar CLI"),
		optionalTool("gh", "pull-request links"),
	}
}

// optionalTool reports whether a companion binary is on PATH.
func optionalTool(name, purpose string) doctorCheck {
	label := "Optional: " + name
	if path, err := exec.LookPath(name); err == nil {
		return doctorCheck{Label: label, Detail: path, OK: true, Optional: true}
	}
	return doctorCheck{
		Label:    label,
		Detail:   fmt.Sprintf("not found on PATH (optional, for %s)", purpose),
		Optional: true,
	}
}

// absolutePath renders a path absolutely for display, falling back to the
// path itself when the working directory cannot be read.
func absolutePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}
