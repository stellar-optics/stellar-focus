package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/fakesource"
	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
	"github.com/stellar-optics/stellar-focus/pkg/ledgerkey"
)

const (
	keyAccount  = "GAAZI4TCR3TY5OJHCTJC2A4QSY6CJWJH5IAJTGKIN2ER7LBNVKOCCWN7"
	keyIssuer   = "GA2JRQOF6EA3HQWDCEDBPPMLYPJCFLDDGYZLEQGMS5SOBQIB3BAFHVAW"
	keyContract = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"
)

func symbolVal(s string) xdr.ScVal {
	sym := xdr.ScSymbol(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}
}

// must unwraps a library builder's result.
func must(t *testing.T) func(string, error) string {
	t.Helper()
	return func(key string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatalf("building the wanted key: %v", err)
		}
		return key
	}
}

// TestLedgerKeySubcommandsMatchTheLibrary checks every subcommand against the
// pkg/ledgerkey builder it exposes.
func TestLedgerKeySubcommandsMatchTheLibrary(t *testing.T) {
	wasm := append([]byte("\x00asm"), 1, 0, 0, 0)
	wasmPath := filepath.Join(t.TempDir(), "contract.wasm")
	if err := os.WriteFile(wasmPath, wasm, 0o600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(wasm)

	usdc, err := xdr.NewCreditAsset("USDC", keyIssuer)
	if err != nil {
		t.Fatal(err)
	}
	account, err := xdr.AddressToAccountId(keyAccount)
	if err != nil {
		t.Fatal(err)
	}
	balanceKey := &xdr.ScVec{symbolVal("Balance"), {
		Type:    xdr.ScValTypeScvAddress,
		Address: &xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &account},
	}}

	const (
		persistent = xdr.ContractDataDurabilityPersistent
		temporary  = xdr.ContractDataDurabilityTemporary
	)
	counter := must(t)(ledgerkey.ContractData(keyContract, symbolVal("counter"), persistent))
	instance := must(t)(ledgerkey.ContractData(keyContract,
		xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance}, persistent))

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"account", []string{"account", keyAccount}, must(t)(ledgerkey.Account(keyAccount))},
		{"credit trustline", []string{"trustline", keyAccount, "USDC:" + keyIssuer},
			must(t)(ledgerkey.Trustline(keyAccount, usdc))},
		{"native trustline", []string{"trustline", keyAccount, "native"},
			must(t)(ledgerkey.Trustline(keyAccount, xdr.MustNewNativeAsset()))},
		{"symbol key", []string{"contract-data", keyContract, "counter"}, counter},
		{"json symbol key", []string{"contract-data", keyContract, `{"symbol":"counter"}`}, counter},
		{"temporary", []string{"contract-data", keyContract, "counter", "--durability", "temporary"},
			must(t)(ledgerkey.ContractData(keyContract, symbolVal("counter"), temporary))},
		{"enum key", []string{"contract-data", keyContract,
			`{"vec":[{"symbol":"Balance"},{"address":"` + keyAccount + `"}]}`},
			must(t)(ledgerkey.ContractData(keyContract,
				xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &balanceKey}, persistent))},
		{"instance", []string{"contract-data", keyContract, "--durability", "instance"}, instance},
		{"instance with a key", []string{"contract-data", keyContract, "admin", "--durability", "instance"}, instance},
		{"code hash", []string{"contract-code", hex.EncodeToString(hash[:])}, must(t)(ledgerkey.ContractCode(hash))},
		{"code file", []string{"contract-code", "--wasm", wasmPath}, must(t)(ledgerkey.ContractCode(hash))},
		{"setting name", []string{"config-setting", "state_archival"},
			ledgerkey.ConfigSetting(xdr.ConfigSettingIdConfigSettingStateArchival)},
		{"setting constant", []string{"config-setting", "CONFIG_SETTING_STATE_ARCHIVAL"},
			ledgerkey.ConfigSetting(xdr.ConfigSettingIdConfigSettingStateArchival)},
		{"setting id", []string{"config-setting", "13"}, ledgerkey.EvictionIterator()},
		{"ttl", []string{"ttl", counter}, must(t)(ledgerkey.TTL(counter))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _, err := run(t, append([]string{"ledger-key"}, tc.args...)...)
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			got := strings.TrimSpace(stdout)
			if got != tc.want {
				t.Fatalf("key = %s, want %s", got, tc.want)
			}

			decoded, err := ledgerkey.Decode(got)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if back := must(t)(ledgerkey.Encode(decoded)); back != got {
				t.Errorf("the key does not round-trip: %s became %s", got, back)
			}
		})
	}
}

// TestLedgerKeyEverySettingByName guards the names derived from the SDK's
// constants: each has to lead back to its own id.
func TestLedgerKeyEverySettingByName(t *testing.T) {
	names := configSettingNames()
	if len(names) < 14 {
		t.Fatalf("only %d settings were found: %v", len(names), names)
	}
	for id, name := range names {
		got, err := parseConfigSetting(name, names)
		if err != nil || int(got) != id {
			t.Errorf("parseConfigSetting(%q) = %d, %v, want %d", name, got, err, id)
		}
	}
}

func TestLedgerKeyRejectsBadInput(t *testing.T) {
	notWasm := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(notWasm, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	accountKey := must(t)(ledgerkey.Account(keyAccount))

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"account", []string{"account", "GBAD"}, "parse account address"},
		{"asset without issuer", []string{"trustline", keyAccount, "USDC"}, "neither native nor CODE:ISSUER"},
		{"asset with a long code", []string{"trustline", keyAccount, "ABCDEFGHIJKLM:" + keyIssuer}, "1 to 12"},
		{"asset with a bad issuer", []string{"trustline", keyAccount, "USDC:GBAD"}, `asset "USDC:GBAD"`},
		{"trustline account", []string{"trustline", "GBAD", "native"}, "parse account address"},
		{"contract", []string{"contract-data", keyAccount, "counter"}, "parse contract address"},
		{"symbol", []string{"contract-data", keyContract, "two words"}, "as JSON"},
		{"json", []string{"contract-data", keyContract, `{"u32":-1}`}, "out of range"},
		{"no storage key", []string{"contract-data", keyContract}, "give the storage key"},
		{"durability", []string{"contract-data", keyContract, "counter", "--durability", "forever"},
			"persistent, temporary, instance"},
		{"short hash", []string{"contract-code", "abcd"}, "64 hex digits"},
		{"hash and file", []string{"contract-code", "abcd", "--wasm", notWasm}, "either a WASM hash or --wasm"},
		{"neither hash nor file", []string{"contract-code"}, "either a WASM hash or --wasm"},
		{"not wasm", []string{"contract-code", "--wasm", notWasm}, "not a WASM binary"},
		{"setting name", []string{"config-setting", "nope"}, "state_archival"},
		{"setting id", []string{"config-setting", "9999"}, "does not exist"},
		{"ttl of an account", []string{"ttl", accountKey}, "type Account"},
		{"ttl of nonsense", []string{"ttl", "AAAA"}, "decode ledger key"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _, err := run(t, append([]string{"ledger-key"}, tc.args...)...)
			if !errors.Is(err, ErrUsage) {
				t.Fatalf("error = %v, want a usage error", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
			if stdout != "" {
				t.Errorf("a failed command printed %q", stdout)
			}
		})
	}
}

func TestLedgerKeyInstanceExplainsTheIgnoredKey(t *testing.T) {
	_, stderr, err := run(t, "ledger-key", "contract-data", keyContract, "admin", "--durability", "instance")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr, "instance entry that holds admin") {
		t.Errorf("stderr does not explain the key: %q", stderr)
	}
}

func TestLedgerKeyCompletion(t *testing.T) {
	stdout, _, err := run(t, "__complete", "ledger-key", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"account", "trustline", "contract-data", "contract-code", "config-setting", "ttl"} {
		if !strings.Contains(stdout, name+"\t") {
			t.Errorf("completion does not list %s:\n%s", name, stdout)
		}
	}

	for want, args := range map[string][]string{
		"state_archival": {"__complete", "ledger-key", "config-setting", "state"},
		"instance":       {"__complete", "ledger-key", "contract-data", "--durability", ""},
	} {
		stdout, _, err := run(t, args...)
		if err != nil || !strings.Contains(stdout, want) {
			t.Errorf("%v does not offer %s: %v\n%s", args, want, err, stdout)
		}
	}
}

// TestLedgerKeyCapture checks --capture does what piping the key into
// focus capture ledger-entry does, its flags included.
func TestLedgerKeyCapture(t *testing.T) {
	key := must(t)(ledgerkey.Account(keyAccount))
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	src.Entries[key] = []capture.Record{{Name: "entry", Type: "LedgerKey", XDR: key, Ledger: 7}}

	withFake(t, src)

	dir := t.TempDir()
	stdout, _, err := run(t, "ledger-key", "account", keyAccount, "--capture", "--out", dir, "--prefix", "mine_")
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(stdout, key) {
		t.Errorf("--capture also printed the key:\n%s", stdout)
	}
	viaKey := loadOnlyFixture(t, dir)
	if viaKey.XDR != key || viaKey.Captured == nil || viaKey.Captured.Ledger != 7 {
		t.Errorf("fixture = %+v", viaKey)
	}

	// The shared flags still reach focus capture itself.
	direct := t.TempDir()
	if _, _, err := run(t, "capture", "ledger-entry", key, "--out", direct, "--prefix", "mine_"); err != nil {
		t.Fatalf("capture ledger-entry: %v", err)
	}
	if got := loadOnlyFixture(t, direct); got.XDR != viaKey.XDR {
		t.Errorf("capture ledger-entry recorded %s, --capture recorded %s", got.XDR, viaKey.XDR)
	}

	if _, _, err := run(t, "ledger-key", "account", keyAccount, "--capture", "--out", ""); !errors.Is(err, ErrUsage) {
		t.Errorf("an empty --out gave %v, want a usage error", err)
	}
}

// loadOnlyFixture reads the one fixture a capture wrote, checking its prefix.
func loadOnlyFixture(t *testing.T, dir string) *golden.Fixture {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "mine_*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("files written = %v, %v, want one with the prefix", files, err)
	}
	fixture, err := golden.Load(files[0])
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}
