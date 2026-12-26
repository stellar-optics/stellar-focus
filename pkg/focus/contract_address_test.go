package focus_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// The contracts two captured testnet transactions deployed, as their metas
// record them: one Stellar Asset Contract through create_contract, and one
// WASM contract with constructor arguments through create_contract_v2.
const (
	deployedAsset    = "USDC:GCBKXSJ6F3R5RF74PGDNSRNWDZACCQWW3XEXZ6EXYTFCANVNJ2GCKXQS"
	deployedDeployer = "GDW7IYQ3ODCBQPZNYSZZMCELWPHHGFAHNVWDEDJAKM64EMTBIGJT4HEX"
)

// deployedSalt is the salt of the create_contract_v2 deployment.
var deployedSalt = [32]byte{
	0x91, 0x81, 0x8b, 0x0a, 0x7d, 0x46, 0x2f, 0x66, 0xfc, 0xba, 0x5a, 0x56, 0x5d, 0x3b, 0x1b, 0x37,
	0x2f, 0xa7, 0xf9, 0x76, 0xb0, 0xe4, 0x70, 0xcb, 0x75, 0x8a, 0x45, 0x44, 0xe1, 0xf4, 0xd3, 0x91,
}

func deployment(t *testing.T, name string) *golden.Fixture {
	t.Helper()
	fixture, err := golden.Load(filepath.Join("testdata", "deployments", name+".golden.json"))
	if err != nil {
		t.Fatalf("loading the %s fixture: %v", name, err)
	}
	return fixture
}

// createdIn reads the address of the one contract a meta creates, straight
// from the generated types, so the expected value does not come from the code
// under test.
func createdIn(t *testing.T, meta *golden.Fixture) string {
	t.Helper()
	var m xdr.TransactionMeta
	if err := xdr.SafeUnmarshalBase64(meta.XDR, &m); err != nil {
		t.Fatalf("decoding the meta: %v", err)
	}
	for _, op := range m.MustV4().Operations {
		for _, change := range op.Changes {
			if change.Created == nil || change.Created.Data.ContractData == nil {
				continue
			}
			data := change.Created.Data.ContractData
			if data.Key.Type == xdr.ScValTypeScvLedgerKeyContractInstance {
				address, err := data.Contract.String()
				if err != nil {
					t.Fatalf("reading the contract address: %v", err)
				}
				return address
			}
		}
	}
	t.Fatal("the meta creates no contract")
	return ""
}

func TestContractAddressMatchesRealDeployments(t *testing.T) {
	t.Parallel()

	meta := deployment(t, "create_contract_v2.meta")
	got, err := focus.ContractAddressFromDeployer(deployedDeployer, deployedSalt, meta.Passphrase())
	if err != nil {
		t.Fatalf("ContractAddressFromDeployer: %v", err)
	}
	if want := createdIn(t, meta); got != want {
		t.Errorf("deployer address = %s, the network created %s", got, want)
	}

	meta = deployment(t, "create_contract.meta")
	got, err = focus.ContractAddressForAsset(deployedAsset, meta.Passphrase())
	if err != nil {
		t.Fatalf("ContractAddressForAsset: %v", err)
	}
	if want := createdIn(t, meta); got != want {
		t.Errorf("asset address = %s, the network created %s", got, want)
	}
}

func TestContractAddressForAssetMatchesTheSDK(t *testing.T) {
	t.Parallel()

	native := xdr.MustNewNativeAsset()
	credit, err := xdr.NewCreditAsset("LONGERCODE", testSource)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		input focus.Value
		asset xdr.Asset
	}{
		"native string": {"native", native},
		"native value":  {native, native},
		"credit string": {"LONGERCODE:" + testSource, credit},
		"credit value":  {credit, credit},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, want := mustAssetContractID(t, tc.asset)
			got, err := focus.ContractAddressForAsset(tc.input, network.TestNetworkPassphrase)
			if err != nil {
				t.Fatalf("ContractAddressForAsset: %v", err)
			}
			if got != want {
				t.Errorf("address = %s, the SDK derives %s", got, want)
			}
		})
	}
}

// A factory is a contract, so a C… deployer has to give a different address
// from any account's.
func TestContractAddressFromContractDeployer(t *testing.T) {
	t.Parallel()

	factory := constructorContractID(t, 0x10)
	a, err := focus.ContractAddressFromDeployer(factory, deployedSalt, network.TestNetworkPassphrase)
	if err != nil {
		t.Fatalf("ContractAddressFromDeployer: %v", err)
	}
	b, err := focus.ContractAddressFromDeployer(factory, [32]byte{}, network.TestNetworkPassphrase)
	if err != nil {
		t.Fatalf("ContractAddressFromDeployer: %v", err)
	}
	if a == b {
		t.Error("two salts gave the same address")
	}
}

func TestContractAddressErrors(t *testing.T) {
	t.Parallel()

	const passphrase = network.TestNetworkPassphrase
	fromAddress := xdr.ContractIdPreimageTypeContractIdPreimageFromAddress
	fromAsset := xdr.ContractIdPreimageTypeContractIdPreimageFromAsset

	for name, tc := range map[string]struct {
		call func() (string, error)
		want string
	}{
		"missing passphrase": {
			func() (string, error) { return focus.ContractAddressFromDeployer(deployedDeployer, deployedSalt, " ") },
			"focus.WithNetworkPassphrase",
		},
		"bad deployer": {
			func() (string, error) { return focus.ContractAddressFromDeployer("GBAD", deployedSalt, passphrase) },
			"not a strkey",
		},
		"bad asset": {
			func() (string, error) { return focus.ContractAddressForAsset("nonsense", passphrase) },
			"reading the asset",
		},
		"pool share": {
			func() (string, error) {
				return focus.ContractAddressForAsset(xdr.TrustLineAsset{
					Type: xdr.AssetTypeAssetTypePoolShare, LiquidityPoolId: &xdr.PoolId{},
				}, passphrase)
			},
			"no Stellar Asset Contract",
		},
		"empty address arm": {
			func() (string, error) {
				return focus.ContractAddress(xdr.ContractIdPreimage{Type: fromAddress}, passphrase)
			},
			"no address arm",
		},
		"empty asset arm": {
			func() (string, error) {
				return focus.ContractAddress(xdr.ContractIdPreimage{Type: fromAsset}, passphrase)
			},
			"no asset arm",
		},
		"unknown type": {
			func() (string, error) { return focus.ContractAddress(xdr.ContractIdPreimage{Type: 9}, passphrase) },
			"unknown contract id preimage type 9",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := tc.call()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestAssertContractCreatedAtPasses(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"create_contract", "create_contract_v2"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			envelope, meta := deployment(t, name+".envelope"), deployment(t, name+".meta")
			want := createdIn(t, meta)

			tb := focustest.New()
			if !focus.AssertContractCreatedAt(tb, envelope.XDR, want,
				focus.WithNetworkPassphrase(envelope.Passphrase())) {
				t.Errorf("envelope: %s", tb.Output())
			}
			// The meta records the address itself, so no passphrase is needed.
			if !focus.AssertContractCreatedAt(tb, meta.XDR, want) {
				t.Errorf("meta: %s", tb.Output())
			}
		})
	}
}

func TestAssertContractCreatedAtMessages(t *testing.T) {
	t.Parallel()

	envelope := deployment(t, "create_contract_v2.envelope")
	meta := deployment(t, "create_contract_v2.meta")
	created := createdIn(t, meta)
	other := constructorContractID(t, 0x10)
	onMainnet, err := focus.ContractAddressFromDeployer(deployedDeployer, deployedSalt, network.PublicNetworkPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	testnet := focus.WithNetworkPassphrase(network.TestNetworkPassphrase)

	for name, tc := range map[string]struct {
		value focus.Value
		want  string
		opts  []focus.Option
		parts []string
	}{
		"wrong address names deployer and salt": {
			envelope.XDR, other, []focus.Option{testnet},
			[]string{"no contract is created at " + other, created, deployedDeployer,
				"91818b0a7d462f66fcba5a565d3b1b372fa7f976b0e470cb758a4544e1f4d391"},
		},
		"wrong network is diagnosed": {
			envelope.XDR, onMainnet, []focus.Option{testnet},
			[]string{"the network passphrase is the difference", network.PublicNetworkPassphrase},
		},
		"missing passphrase says how to supply it": {
			envelope.XDR, created, nil,
			[]string{"no network passphrase was given", "focus.WithNetworkPassphrase", "fixture.Passphrase()"},
		},
		"asset deployment names the asset": {
			deployment(t, "create_contract.envelope").XDR, other, []focus.Option{testnet},
			[]string{"from asset " + deployedAsset},
		},
		"envelope without a deployment": {
			buildEnvelope(t), created, []focus.Option{testnet},
			[]string{"no operation in this envelope creates a contract", "pass the meta"},
		},
		"meta with another contract": {
			meta.XDR, other, nil,
			[]string{"no contract was created at " + other, created},
		},
		"meta without a deployment": {
			xdr.TransactionMeta{V: 4, V4: &xdr.TransactionMetaV4{}}, created, nil,
			[]string{"created no contract"},
		},
		"neither envelope nor meta": {
			"AAAA", created, nil,
			[]string{"TransactionEnvelope", "TransactionMeta"},
		},
		"bad wanted address": {
			meta.XDR, deployedDeployer, nil,
			[]string{"not a strkey contract (C…) address"},
		},
		"label": {
			meta.XDR, other, []focus.Option{focus.WithLabel("factory")},
			[]string{"AssertContractCreatedAt [factory]"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tb := focustest.New()
			if focus.AssertContractCreatedAt(tb, tc.value, tc.want, tc.opts...) {
				t.Fatal("the assertion passed, want a failure")
			}
			msg, err := tb.Message()
			if err != nil {
				t.Fatalf("want exactly one failure: %v", err)
			}
			for _, part := range tc.parts {
				if !strings.Contains(msg, part) {
					t.Errorf("message does not contain %q:\n%s", part, msg)
				}
			}
		})
	}
}

func ExampleContractAddressFromDeployer() {
	// The salt a deployment script uses; any 32 bytes.
	salt := [32]byte{31: 1}
	address, err := focus.ContractAddressFromDeployer(
		"GDW7IYQ3ODCBQPZNYSZZMCELWPHHGFAHNVWDEDJAKM64EMTBIGJT4HEX", salt, network.TestNetworkPassphrase)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(address)
	// Output: CDYIO2VJK2ZHKUAIOWW7FCYYJKZOTHGLUSZLVCWL42PPXDFQ3RQOM6QV
}

func ExampleAssertContractCreatedAt() {
	var t *testing.T // the test's own *testing.T

	_ = func() {
		fixture, err := golden.Load("testdata/deploy.golden.json")
		if err != nil {
			t.Fatal(err)
		}
		want, err := focus.ContractAddressFromDeployer(
			"GDW7IYQ3ODCBQPZNYSZZMCELWPHHGFAHNVWDEDJAKM64EMTBIGJT4HEX", [32]byte{31: 1}, fixture.Passphrase())
		if err != nil {
			t.Fatal(err)
		}
		focus.AssertContractCreatedAt(t, fixture.XDR, want,
			focus.WithNetworkPassphrase(fixture.Passphrase()))
	}
}
