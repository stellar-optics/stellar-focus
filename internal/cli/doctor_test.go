package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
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

// rpcHandler answers getHealth and getNetwork like Soroban RPC.
func rpcHandler(status, passphrase string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		result := fmt.Sprintf(`{"status":%q,"latestLedger":200,"oldestLedger":100,`+
			`"latestLedgerCloseTime":"2","oldestLedgerCloseTime":"1"}`, status)
		if req.Method == "getNetwork" {
			result = fmt.Sprintf(`{"passphrase":%q,"protocolVersion":23}`, passphrase)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	}
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func TestDoctorProbes(t *testing.T) {
	t.Parallel()

	const testnet = "Test SDF Network ; September 2015"
	horizonRoot := `{"network_passphrase":"` + testnet + `","core_supported_protocol_version":23,"current_protocol_version":23}`
	behind := `{"network_passphrase":"` + testnet + `","core_supported_protocol_version":22,"current_protocol_version":23}`

	tests := []struct {
		name    string
		probe   func(context.Context, string, string, time.Duration) doctorCheck
		handler http.HandlerFunc
		ok      bool
		want    []string
	}{
		{name: "healthy rpc", probe: probeRPC, handler: rpcHandler("healthy", testnet), ok: true,
			want: []string{"latest ledger 200", "retains from ledger 100", testnet}},
		{name: "unhealthy rpc", probe: probeRPC, handler: rpcHandler("unhealthy", testnet),
			want: []string{"unhealthy"}},
		{name: "rpc on the wrong network", probe: probeRPC, handler: rpcHandler("healthy", "Other"),
			want: []string{`"Other"`, testnet}},
		{name: "horizon given as rpc", probe: probeRPC, handler: respond(http.StatusMethodNotAllowed, horizonRoot),
			want: []string{"405"}},
		{name: "website given as rpc", probe: probeRPC, handler: respond(http.StatusOK, "<html></html>"),
			want: []string{"getHealth failed"}},
		{name: "healthy horizon", probe: probeHorizon, handler: respond(http.StatusOK, horizonRoot), ok: true,
			want: []string{"protocol 23"}},
		{name: "horizon on the wrong network", probe: probeHorizon,
			handler: respond(http.StatusOK, `{"network_passphrase":"Other"}`), want: []string{`"Other"`, testnet}},
		{name: "horizon behind the network", probe: probeHorizon, handler: respond(http.StatusOK, behind),
			want: []string{"behind the network"}},
		{name: "horizon not found", probe: probeHorizon, handler: respond(http.StatusNotFound, ""),
			want: []string{"404"}},
		{name: "website given as horizon", probe: probeHorizon, handler: respond(http.StatusOK, "<html></html>"),
			want: []string{"not a Horizon root"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(tc.handler)
			t.Cleanup(srv.Close)

			check := tc.probe(context.Background(), srv.URL, testnet, 10*time.Second)
			if check.OK != tc.ok {
				t.Errorf("OK = %v, want %v: %s", check.OK, tc.ok, check.Detail)
			}
			for _, want := range tc.want {
				if !strings.Contains(check.Detail, want) && !strings.Contains(check.Detail, strings.Trim(want, `"`)) {
					t.Errorf("detail %q does not mention %q", check.Detail, want)
				}
			}
		})
	}
}
