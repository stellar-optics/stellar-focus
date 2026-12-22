package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/scvaljson"
	"github.com/stellar-optics/stellar-focus/pkg/ledgerkey"
)

// keyCapture is the ledger-key flag that records the entry instead of printing
// its key. It is not a setting, so it is read from the flag alone: a
// FOCUS_CAPTURE left in an environment should not turn printing a key into a
// network request.
const keyCapture = "capture"

// wasmMagic opens every WebAssembly binary.
var wasmMagic = []byte("\x00asm")

var assetCodePattern = regexp.MustCompile(`^[a-zA-Z0-9]{1,12}$`)

// newLedgerKeyCmd builds the `focus ledger-key` command group: one subcommand
// per kind of entry, each a thin layer over the pkg/ledgerkey builder.
func newLedgerKeyCmd(cfg *config, stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ledger-key",
		Short: "Construct a base64 LedgerKey for capture",
		Long: `Build the base64 LedgerKey that focus capture ledger-entry takes, from the
values you already have: an address, an asset, a contract id, a WASM hash.

The key is printed to standard output. With --capture the entry it names is
recorded instead, exactly as focus capture ledger-entry would, and the capture
flags (--out, --prefix, --force, --sanitize and the rest) apply.`,
		Example: `  focus ledger-key trustline GABC… USDC:GA5Z…
  focus ledger-key contract-data CABC… '{"vec":[{"symbol":"Balance"},{"address":"GABC…"}]}'
  focus ledger-key contract-code --wasm target/contract.wasm
  focus ledger-key config-setting state_archival --capture --out testdata/
  focus ledger-key ttl "$(focus ledger-key contract-data CABC… counter)"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	var record bool
	cmd.PersistentFlags().BoolVar(&record, keyCapture, false,
		"record the ledger entry as a fixture instead of printing its key")
	declareCaptureFlags(cmd)

	// emit finishes every subcommand: print the key, or capture its entry.
	emit := func(cmd *cobra.Command, key string) error {
		if !record {
			_, err := fmt.Fprintln(stdout, key)
			return err
		}
		// These flags share their keys with focus capture's. Viper keeps one
		// flag per key, so they are bound only once this command is known to
		// be the one running; binding both at start-up would disconnect
		// capture's own.
		cfg.bindCaptureKeys(cmd.Flags())
		if err := cfg.validate(); err != nil {
			return err
		}
		return captureLedgerEntry(cmd.Context(), cfg, key, stdout)
	}

	cmd.AddCommand(
		newAccountKeyCmd(emit),
		newTrustlineKeyCmd(emit),
		newContractDataKeyCmd(emit, stderr),
		newContractCodeKeyCmd(emit),
		newConfigSettingKeyCmd(emit),
		newTTLKeyCmd(emit),
	)
	return cmd
}

// emitKey prints a key or captures the entry it names.
type emitKey func(cmd *cobra.Command, key string) error

func newAccountKeyCmd(emit emitKey) *cobra.Command {
	return &cobra.Command{
		Use:   "account <G...>",
		Short: "Encode an account LedgerKey",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key, err := ledgerkey.Account(args[0])
			if err != nil {
				return usageErrorf("%v", err)
			}
			return emit(cmd, key)
		},
	}
}

func newTrustlineKeyCmd(emit emitKey) *cobra.Command {
	return &cobra.Command{
		Use:     "trustline <G...> <CODE:ISSUER|native>",
		Short:   "Encode a trustline LedgerKey",
		Example: `  focus ledger-key trustline GABC… USDC:GA5Z…`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			asset, err := parseAsset(args[1])
			if err != nil {
				return usageErrorf("%v", err)
			}
			key, err := ledgerkey.Trustline(args[0], asset)
			if err != nil {
				return usageErrorf("%v", err)
			}
			return emit(cmd, key)
		},
	}
}

// parseAsset reads "native" or "CODE:ISSUER".
func parseAsset(s string) (xdr.Asset, error) {
	if strings.EqualFold(s, "native") {
		return xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}, nil
	}
	code, issuer, ok := strings.Cut(s, ":")
	if !ok || !assetCodePattern.MatchString(code) {
		return xdr.Asset{}, fmt.Errorf("asset %q is neither native nor CODE:ISSUER, "+
			"where CODE is 1 to 12 letters or digits", s)
	}
	asset, err := xdr.NewCreditAsset(code, issuer)
	if err != nil {
		return xdr.Asset{}, fmt.Errorf("asset %q: %w", s, err)
	}
	return asset, nil
}

// The --durability values. Instance is not a durability the protocol knows: an
// instance entry is persistent, and what sets it apart is its key.
const (
	durabilityPersistent = "persistent"
	durabilityTemporary  = "temporary"
	durabilityInstance   = "instance"
)

var durabilities = []string{durabilityPersistent, durabilityTemporary, durabilityInstance}

func newContractDataKeyCmd(emit emitKey, stderr io.Writer) *cobra.Command {
	var durability string
	cmd := &cobra.Command{
		Use:   "contract-data <C...> <key-scval-json|symbol>",
		Short: "Encode a contract storage LedgerKey",
		Long: `Encode the LedgerKey of one entry in a contract's storage.

The storage key is a bare symbol, or the simplified JSON form lens uses for
Soroban values: a single-key object names the type, as in {"symbol":"Balance"},
{"u32":7}, {"address":"GABC…"} or {"vec":[…]}. A #[contracttype] enum key such as
DataKey::Balance(user) is a vec of the variant's name and its fields.

Instance storage is not stored entry by entry: the whole map lives inside the
contract's instance entry. With --durability instance the key printed is that
entry's, and the storage key may be left out.`,
		Example: `  focus ledger-key contract-data CABC… counter
  focus ledger-key contract-data CABC… '{"vec":[{"symbol":"Balance"},{"address":"GABC…"}]}'
  focus ledger-key contract-data CABC… --durability instance`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				storageKey xdr.ScVal
				kind       = xdr.ContractDataDurabilityPersistent
				err        error
			)
			if len(args) == 2 {
				if storageKey, err = parseStorageKey(args[1]); err != nil {
					return usageErrorf("storage key: %v", err)
				}
			}

			switch durability {
			case durabilityInstance:
				if len(args) == 2 {
					fmt.Fprintf(stderr, "note: instance storage has no entries of its own; "+
						"this is the key of the contract instance entry that holds %s\n", args[1])
				}
				storageKey = xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance}
			case durabilityPersistent, durabilityTemporary:
				if len(args) != 2 {
					return usageErrorf("give the storage key, or --durability instance for the contract instance entry")
				}
				if durability == durabilityTemporary {
					kind = xdr.ContractDataDurabilityTemporary
				}
			default:
				return usageErrorf("--durability must be one of %s, got %q",
					strings.Join(durabilities, ", "), durability)
			}

			key, err := ledgerkey.ContractData(args[0], storageKey, kind)
			if err != nil {
				return usageErrorf("%v", err)
			}
			return emit(cmd, key)
		},
	}
	cmd.Flags().StringVar(&durability, "durability", durabilityPersistent,
		"storage the entry lives in: persistent, temporary or instance")
	completeFlag(cmd, "durability", durabilities)
	return cmd
}

// parseStorageKey reads a bare symbol or the JSON form of a value. The first
// character decides, because no symbol starts with one that opens JSON.
func parseStorageKey(s string) (xdr.ScVal, error) {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, `"`) {
		return scvaljson.Parse([]byte(trimmed))
	}
	key, err := scvaljson.Symbol(trimmed)
	if err != nil {
		return xdr.ScVal{}, fmt.Errorf(`%w; write any other kind of key as JSON, such as {"u32": 7}`, err)
	}
	return key, nil
}

func newContractCodeKeyCmd(emit emitKey) *cobra.Command {
	var wasmPath string
	cmd := &cobra.Command{
		Use:   "contract-code <wasm-hash-hex>",
		Short: "Encode a contract code LedgerKey",
		Long: `Encode the LedgerKey of uploaded contract code, from the hash of its WASM or,
with --wasm, from the file itself.`,
		Example: `  focus ledger-key contract-code 0102030405060708090a0b0c0d0e0f10…
  focus ledger-key contract-code --wasm target/contract.wasm`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 1) == (wasmPath != "") {
				return usageErrorf("give either a WASM hash or --wasm <file>")
			}

			var hash [sha256.Size]byte
			if wasmPath != "" {
				code, err := os.ReadFile(wasmPath)
				if err != nil {
					return fmt.Errorf("reading the WASM: %w", err)
				}
				if !bytes.HasPrefix(code, wasmMagic) {
					return usageErrorf("%s is not a WASM binary", wasmPath)
				}
				hash = sha256.Sum256(code)
			} else {
				raw, err := hex.DecodeString(args[0])
				if err != nil || len(raw) != len(hash) {
					return usageErrorf("WASM hash %q is not %d hex digits", args[0], 2*len(hash))
				}
				copy(hash[:], raw)
			}

			key, err := ledgerkey.ContractCode(hash)
			if err != nil {
				return err
			}
			return emit(cmd, key)
		},
	}
	cmd.Flags().StringVar(&wasmPath, "wasm", "", "hash this WASM file instead of taking a hash")
	return cmd
}

func newConfigSettingKeyCmd(emit emitKey) *cobra.Command {
	names := configSettingNames()
	return &cobra.Command{
		Use:   "config-setting <name|id>",
		Short: "Encode a network configuration setting LedgerKey",
		Long: "Encode the LedgerKey of a network configuration setting, named or by its\n" +
			"ConfigSettingID. The CONFIG_SETTING_ prefix and the case are optional.\n\n" +
			"Settings:\n  " + strings.Join(names, "\n  "),
		Example: `  focus ledger-key config-setting state_archival
  focus ledger-key config-setting 10`,
		Args:      cobra.ExactArgs(1),
		ValidArgs: names,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseConfigSetting(args[0], names)
			if err != nil {
				return usageErrorf("%v", err)
			}
			return emit(cmd, ledgerkey.ConfigSetting(id))
		},
	}
}

// configSettingNames lists the settings the SDK knows, indexed by id. The enum
// is contiguous from zero, so a setting a protocol upgrade adds appears here
// with the SDK that defines it.
func configSettingNames() []string {
	var names []string
	for i := int32(0); xdr.ConfigSettingId(i).ValidEnum(i); i++ {
		name := strings.TrimPrefix(xdr.ConfigSettingId(i).String(), "ConfigSettingIdConfigSetting")
		var b strings.Builder
		for j, r := range name {
			if j > 0 && unicode.IsUpper(r) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		}
		names = append(names, b.String())
	}
	return names
}

func parseConfigSetting(s string, names []string) (xdr.ConfigSettingId, error) {
	if id, err := strconv.Atoi(s); err == nil {
		if id < 0 || id >= len(names) {
			return 0, fmt.Errorf("config setting id %d does not exist; ids run from 0 to %d", id, len(names)-1)
		}
		return xdr.ConfigSettingId(id), nil
	}

	want := strings.ReplaceAll(strings.ToLower(s), "-", "_")
	want = strings.TrimPrefix(want, "config_setting_")
	for id, name := range names {
		if name == want {
			return xdr.ConfigSettingId(id), nil
		}
	}
	return 0, fmt.Errorf("unknown config setting %q; want an id or one of %s", s, strings.Join(names, ", "))
}

func newTTLKeyCmd(emit emitKey) *cobra.Command {
	return &cobra.Command{
		Use:   "ttl <base64-key>",
		Short: "Encode the TTL LedgerKey of a contract data or code entry",
		Long: `Encode the LedgerKey of the TTL entry that says how long another entry lives.

Only contract data and contract code have one, so those are the keys it takes.`,
		Example: `  focus ledger-key ttl "$(focus ledger-key contract-data CABC… counter)"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := ledgerkey.Decode(args[0])
			if err != nil {
				return usageErrorf("%v", err)
			}
			// The library hashes any key it is given. Here that would print a
			// well-formed key for an entry the ledger can never hold.
			switch target.Type {
			case xdr.LedgerEntryTypeContractData, xdr.LedgerEntryTypeContractCode:
			default:
				return usageErrorf("only contract data and contract code have a TTL; this is the key of a ledger entry of type %s",
					strings.TrimPrefix(target.Type.String(), "LedgerEntryType"))
			}
			key, err := ledgerkey.TTL(args[0])
			if err != nil {
				return err
			}
			return emit(cmd, key)
		},
	}
}

// completeFlag offers fixed values for a flag in shell completion. A missing
// flag is a programming error in this package, so it fails fast at start-up.
func completeFlag(cmd *cobra.Command, flag string, values []string) {
	if err := cmd.RegisterFlagCompletionFunc(flag,
		cobra.FixedCompletions(values, cobra.ShellCompDirectiveNoFileComp)); err != nil {
		panic(fmt.Sprintf("focus: completing --%s: %v", flag, err))
	}
}
