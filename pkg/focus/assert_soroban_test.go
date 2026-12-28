package focus_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

func uploadWasmOperation(wasm []byte) xdr.Operation {
	return xdr.Operation{
		Body: xdr.OperationBody{
			Type: xdr.OperationTypeInvokeHostFunction,
			InvokeHostFunctionOp: &xdr.InvokeHostFunctionOp{
				HostFunction: xdr.HostFunction{
					Type: xdr.HostFunctionTypeHostFunctionTypeUploadContractWasm,
					Wasm: &wasm,
				},
			},
		},
	}
}

func createContractOperation(hash xdr.Hash) xdr.Operation {
	return xdr.Operation{
		Body: xdr.OperationBody{
			Type: xdr.OperationTypeInvokeHostFunction,
			InvokeHostFunctionOp: &xdr.InvokeHostFunctionOp{
				HostFunction: xdr.HostFunction{
					Type: xdr.HostFunctionTypeHostFunctionTypeCreateContract,
					CreateContract: &xdr.CreateContractArgs{
						Executable: xdr.ContractExecutable{
							Type:     xdr.ContractExecutableTypeContractExecutableWasm,
							WasmHash: &hash,
						},
					},
				},
			},
		},
	}
}

func TestAssertContractWasmHashUpload(t *testing.T) {
	t.Parallel()

	wasm := []byte("\x00asm fake wasm bytecode for a test fixture")
	want := sha256.Sum256(wasm)

	tb := focustest.New()
	if !focus.AssertContractWasmHash(tb, uploadWasmOperation(wasm), want) {
		t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
	}
}

func TestAssertContractWasmHashCreateContract(t *testing.T) {
	t.Parallel()

	var hash xdr.Hash
	for i := range hash {
		hash[i] = byte(i + 1)
	}

	tb := focustest.New()
	if !focus.AssertContractWasmHash(tb, createContractOperation(hash), [32]byte(hash)) {
		t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
	}
}

func TestAssertContractWasmHashMismatch(t *testing.T) {
	t.Parallel()

	var hash, want xdr.Hash
	for i := range hash {
		hash[i] = 0x11
		want[i] = 0x11
	}
	want[5] = 0x99

	tb := focustest.New()
	if focus.AssertContractWasmHash(tb, createContractOperation(hash), [32]byte(want)) {
		t.Fatal("assertion unexpectedly passed")
	}
	msg := tb.Output()
	if !strings.Contains(msg, "^") {
		t.Errorf("failure message does not highlight the differing character:\n%s", msg)
	}

	tb2 := focustest.New()
	require.ContractWasmHash(tb2, createContractOperation(hash), [32]byte(want))
	if !tb2.FatalfCalled() {
		t.Errorf("require.ContractWasmHash did not stop the test on a mismatch:\n%s", tb2.Output())
	}
}

func TestAssertContractWasmHashWrongOperation(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	op := xdr.Operation{Body: xdr.OperationBody{Type: xdr.OperationTypePayment}}
	if focus.AssertContractWasmHash(tb, op, [32]byte{}) {
		t.Fatal("assertion unexpectedly passed for a non-InvokeHostFunction operation")
	}
}

func TestAssertContractWasmHashCreateContractWithoutWasm(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	op := xdr.Operation{
		Body: xdr.OperationBody{
			Type: xdr.OperationTypeInvokeHostFunction,
			InvokeHostFunctionOp: &xdr.InvokeHostFunctionOp{
				HostFunction: xdr.HostFunction{
					Type: xdr.HostFunctionTypeHostFunctionTypeCreateContract,
					CreateContract: &xdr.CreateContractArgs{
						Executable: xdr.ContractExecutable{
							Type: xdr.ContractExecutableTypeContractExecutableStellarAsset,
						},
					},
				},
			},
		},
	}
	if focus.AssertContractWasmHash(tb, op, [32]byte{}) {
		t.Fatal("assertion unexpectedly passed for a non-WASM executable")
	}
}

// instanceRunning builds a contract instance entry whose executable is the
// WASM with the given hash.
func instanceRunning(t *testing.T, contract string, hash [32]byte, storage ...xdr.ScMapEntry) xdr.LedgerEntry {
	t.Helper()
	e := contractInstanceEntry(t, contract, storage...)
	h := xdr.Hash(hash)
	e.Data.ContractData.Val.Instance.Executable.WasmHash = &h
	return e
}

func codeEntry(code []byte) xdr.LedgerEntry {
	return xdr.LedgerEntry{Data: xdr.LedgerEntryData{
		Type:         xdr.LedgerEntryTypeContractCode,
		ContractCode: &xdr.ContractCodeEntry{Hash: xdr.Hash(sha256.Sum256(code)), Code: code},
	}}
}

func TestAssertContractUpgraded(t *testing.T) {
	t.Parallel()

	contract := constructorContractID(t, 9)
	v1, v2 := []byte("contract wasm v1"), []byte("contract wasm v2, larger")
	h1, h2 := sha256.Sum256(v1), sha256.Sum256(v2)
	admin := xdr.ScMapEntry{Key: scSymbol("Admin"), Val: scAddress(t, testSource)}

	for version, build := range metaBuilders {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			upgrade := build(t,
				created(codeEntry(v2)),
				stateOf(instanceRunning(t, contract, h1, admin)),
				updated(instanceRunning(t, contract, h2, admin)))
			storageOnly := build(t,
				stateOf(instanceRunning(t, contract, h1, admin)),
				updated(instanceRunning(t, contract, h1)))
			deploy := build(t, created(instanceRunning(t, contract, h1)))
			unrelated := build(t, created(persistent(t, contract, scSymbol("k"), scU32(1))))

			tb := focustest.New()
			if !focus.AssertContractUpgraded(tb, upgrade, contract, h1, h2) ||
				!focus.AssertContractUpgraded(tb, upgrade, contract, [32]byte{}, h2) {
				t.Fatalf("the upgrade was not recognised:\n%s", tb.Output())
			}
			for name, meta := range map[string]string{"storage only": storageOnly, "deploy": deploy, "unrelated": unrelated} {
				if !focus.AssertContractNotUpgraded(tb, meta, contract) {
					t.Errorf("%s: reported as an upgrade:\n%s", name, tb.Output())
				}
			}

			cases := []struct {
				name     string
				meta     string
				from, to [32]byte
				want     []string
			}{
				{"wrong target", upgrade, h1, h1, []string{
					"was not upgraded as wanted",
					"to:   want wasm " + hexOf(h1),
					"got  wasm " + hexOf(h2) + " (24 bytes of code)",
				}},
				{"wrong source", upgrade, h2, h2, []string{"from: want wasm " + hexOf(h2)}},
				{"storage write only", storageOnly, [32]byte{}, h1, []string{"the executable did not change"}},
				{"deployment", deploy, [32]byte{}, h1, []string{"that is a deployment, not an upgrade"}},
				{"instance untouched", unrelated, [32]byte{}, h1, []string{"did not touch the contract instance", `"k"`}},
				{"zero target", upgrade, h1, [32]byte{}, []string{"toHash is zero"}},
			}
			for _, tc := range cases {
				tb := focustest.New()
				if focus.AssertContractUpgraded(tb, tc.meta, contract, tc.from, tc.to) {
					t.Errorf("%s: passed", tc.name)
					continue
				}
				for _, w := range tc.want {
					if !strings.Contains(tb.Output(), w) {
						t.Errorf("%s: output lacks %q:\n%s", tc.name, w, tb.Output())
					}
				}
			}

			tb = focustest.New()
			if focus.AssertContractNotUpgraded(tb, upgrade, contract) {
				t.Fatal("AssertContractNotUpgraded passed an upgrade")
			}
			for _, w := range []string{"was upgraded", "from: wasm " + hexOf(h1), "to:   wasm " + hexOf(h2) + " (24 bytes of code)"} {
				if !strings.Contains(tb.Output(), w) {
					t.Errorf("output lacks %q:\n%s", w, tb.Output())
				}
			}
		})
	}
}

func TestRequireContractUpgradeMirrors(t *testing.T) {
	t.Parallel()
	contract := constructorContractID(t, 9)
	h1, h2 := sha256.Sum256([]byte("a")), sha256.Sum256([]byte("b"))
	meta := metaV3WithTx(t, []xdr.LedgerEntryChange{
		stateOf(instanceRunning(t, contract, h1)), updated(instanceRunning(t, contract, h2))})

	for name, call := range map[string]func(*focustest.TB){
		"ContractUpgraded":    func(tb *focustest.TB) { require.ContractUpgraded(tb, meta, contract, h2, h1) },
		"ContractNotUpgraded": func(tb *focustest.TB) { require.ContractNotUpgraded(tb, meta, contract) },
	} {
		tb := focustest.New()
		call(tb)
		if tb.FatalCount() == 0 || tb.ErrorCount() != 0 {
			t.Errorf("%s did not stop the test:\n%s", name, tb.Output())
		}
	}
}

func hexOf(h [32]byte) string { return hex.EncodeToString(h[:]) }
