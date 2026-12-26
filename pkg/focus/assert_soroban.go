package focus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// AssertContractWasmHash checks that an InvokeHostFunction operation
// references the wanted WASM hash, whether the operation uploads the
// bytecode directly or creates a contract instance from an
// already-uploaded hash.
//
// For HostFunctionTypeUploadContractWasm, wantHash is compared against the
// SHA-256 of the uploaded bytecode — the hash the protocol assigns the code
// once the upload lands. For HostFunctionTypeCreateContract with a WASM
// executable, wantHash is compared against the hash the operation names
// directly.
func AssertContractWasmHash(t TB, op Value, wantHash [32]byte, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertContractWasmHash"
	operation, decoded := operationFrom(t, assertion, op)
	if !decoded {
		return false
	}
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	got, ok := wasmHashOf(t, name, operation)
	if !ok {
		return false
	}

	if got == wantHash {
		return true
	}

	t.Errorf("%s: WASM hash does not match\n%s",
		name, indent(highlightHexDiff(hex.EncodeToString(wantHash[:]), hex.EncodeToString(got[:]))))
	return false
}

// wasmHashOf reads the WASM hash an InvokeHostFunction operation carries,
// computing it from the uploaded bytecode for an upload and reading it
// directly for a contract creation.
func wasmHashOf(t TB, assertion string, op xdr.Operation) ([32]byte, bool) {
	t.Helper()

	if op.Body.Type != xdr.OperationTypeInvokeHostFunction || op.Body.InvokeHostFunctionOp == nil {
		t.Errorf("%s: operation is %s, want InvokeHostFunction",
			assertion, operationTypeName(op.Body.Type))
		return [32]byte{}, false
	}

	var (
		hash  [32]byte
		found bool
		fail  string
	)
	ok := guard(t, assertion, func() {
		hf := op.Body.InvokeHostFunctionOp.HostFunction
		switch hf.Type {
		case xdr.HostFunctionTypeHostFunctionTypeUploadContractWasm:
			if hf.Wasm == nil {
				fail = "the operation uploads no WASM bytecode"
				return
			}
			hash = sha256.Sum256(*hf.Wasm)
			found = true
		case xdr.HostFunctionTypeHostFunctionTypeCreateContract:
			if hf.CreateContract == nil {
				fail = "the operation carries no create-contract arguments"
				return
			}
			exec := hf.CreateContract.Executable
			if exec.Type != xdr.ContractExecutableTypeContractExecutableWasm || exec.WasmHash == nil {
				fail = fmt.Sprintf("the contract executable is %s, not a WASM hash",
					strings.TrimPrefix(exec.Type.String(), "ContractExecutableTypeContractExecutable"))
				return
			}
			hash = [32]byte(*exec.WasmHash)
			found = true
		default:
			fail = fmt.Sprintf("host function is %s, want UploadContractWasm or CreateContract",
				describeHostFunction(&hf))
		}
	})
	if !ok {
		return [32]byte{}, false
	}
	if !found {
		t.Errorf("%s: %s", assertion, fail)
		return [32]byte{}, false
	}
	return hash, true
}

// AssertContractUpgraded checks that a transaction upgraded a contract: that
// its contract instance entry's executable changed from fromHash to toHash.
//
// An upgradeable contract calls update_current_contract_wasm, which rewrites
// the executable of its instance entry — the ContractData entry keyed
// ScvLedgerKeyContractInstance — inside an InvokeHostFunction call. That is
// how an admin key replaces a contract's code, so a regression test should
// pin the hash the upgrade path installs. AssertContractWasmHash cannot see
// it, because it reads an operation, not what the operation did; this reads
// the instance entry before and after the transaction in the meta, V3 and V4
// alike.
//
// A zero fromHash accepts any previous hash. The executable must actually
// change: a transaction that rewrites the instance with the hash it already
// had, or that only creates the contract, did not upgrade it.
//
// A failure shows both hashes in hex, with the code size of each WASM whose
// ContractCode entry the meta carries — an upgrade usually uploads the new
// code in an earlier transaction, so the size is shown only when available.
func AssertContractUpgraded(t TB, meta Value, contract string, fromHash, toHash [32]byte) bool {
	t.Helper()
	const assertion = "AssertContractUpgraded"

	if toHash == ([32]byte{}) {
		t.Errorf("%s: toHash is zero; pass the hash of the WASM the upgrade installs", assertion)
		return false
	}
	up, ok := readContractUpgrade(t, assertion, meta, contract)
	if !ok {
		return false
	}

	switch {
	case !up.found:
		t.Errorf("%s: the transaction did not touch the contract instance of %s, so it did not upgrade it\n\n%s",
			assertion, shorten(up.contract), indent(describeOtherChanges(newSpecIndex(nil), up.contract, up.others)))
		return false
	case up.before == nil:
		t.Errorf("%s: the transaction created the contract instance of %s with %s; "+
			"that is a deployment, not an upgrade", assertion, shorten(up.contract), up.describe(up.after))
		return false
	case up.after == nil:
		t.Errorf("%s: the transaction removed the contract instance of %s, which ran %s",
			assertion, shorten(up.contract), up.describe(up.before))
		return false
	}

	from, to := *up.before, *up.after
	var problems []string
	if from.equal(to) {
		problems = append(problems, fmt.Sprintf("the executable did not change: it is still %s", up.describe(&to)))
	}
	if fromHash != ([32]byte{}) && !from.isWasm(fromHash) {
		problems = append(problems, fmt.Sprintf("from: want %s\n      got  %s",
			up.describeHash(fromHash), up.describe(&from)))
	}
	if !to.isWasm(toHash) {
		problems = append(problems, fmt.Sprintf("to:   want %s\n      got  %s",
			up.describeHash(toHash), up.describe(&to)))
	}
	if len(problems) == 0 {
		return true
	}
	t.Errorf("%s: contract %s was not upgraded as wanted\n%s\n\n  before: %s\n  after:  %s",
		assertion, shorten(up.contract), indent(strings.Join(problems, "\n")),
		up.describe(&from), up.describe(&to))
	return false
}

// AssertContractNotUpgraded checks that a transaction left a contract's
// executable alone: the contract instance entry either was not touched or
// still runs the code it ran before.
//
// It is the assertion for the paths that must not upgrade — a call from a
// key that is not the admin, a failed authorization — where a test wants to
// prove the WASM hash is unchanged rather than only that the call returned
// an error. Instance storage writes that leave the executable alone pass,
// and so does the transaction that created the contract.
func AssertContractNotUpgraded(t TB, meta Value, contract string) bool {
	t.Helper()
	const assertion = "AssertContractNotUpgraded"

	up, ok := readContractUpgrade(t, assertion, meta, contract)
	if !ok {
		return false
	}
	switch {
	case !up.found, up.before == nil:
		return true
	case up.after == nil:
		t.Errorf("%s: the transaction removed the contract instance of %s, which ran %s",
			assertion, shorten(up.contract), up.describe(up.before))
		return false
	case up.before.equal(*up.after):
		return true
	}
	t.Errorf("%s: contract %s was upgraded\n  from: %s\n  to:   %s",
		assertion, shorten(up.contract), up.describe(up.before), up.describe(up.after))
	return false
}

// executable is a contract instance's executable, read safely.
type executable struct {
	wasm bool
	hash [32]byte
	// kind names a non-WASM executable, such as the Stellar Asset Contract.
	kind string
}

func (e executable) equal(o executable) bool {
	return e.wasm == o.wasm && e.hash == o.hash && e.kind == o.kind
}

func (e executable) isWasm(h [32]byte) bool { return e.wasm && e.hash == h }

// contractUpgrade is what a transaction did to one contract's executable.
type contractUpgrade struct {
	contract      string
	found         bool
	before, after *executable
	// codeSizes maps a WASM hash to the size of the code the meta carries.
	codeSizes map[[32]byte]int
	// others lists the contract's other changed storage, for a contract
	// whose instance was not touched.
	others []dataTransition
}

func (u contractUpgrade) describe(e *executable) string {
	if e == nil {
		return "(no executable)"
	}
	if !e.wasm {
		return e.kind
	}
	return u.describeHash(e.hash)
}

func (u contractUpgrade) describeHash(h [32]byte) string {
	out := "wasm " + hex.EncodeToString(h[:])
	if size, ok := u.codeSizes[h]; ok {
		out += fmt.Sprintf(" (%d bytes of code)", size)
	}
	return out
}

// readContractUpgrade reads a contract's instance executable before and
// after a transaction.
func readContractUpgrade(t TB, assertion string, meta Value, contract string) (contractUpgrade, bool) {
	t.Helper()
	contract, ok := contractAddressArg(t, assertion, contract)
	if !ok {
		return contractUpgrade{}, false
	}
	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return contractUpgrade{}, false
	}

	up := contractUpgrade{contract: contract, codeSizes: map[[32]byte]int{}}
	if !guard(t, assertion, func() {
		for _, c := range changes {
			if c.entryType != xdr.LedgerEntryTypeContractCode || c.entry == nil {
				continue
			}
			if code, ok := c.entry.Data.GetContractCode(); ok {
				up.codeSizes[[32]byte(code.Hash)] = len(code.Code)
			}
		}
		for _, tr := range contractDataTransitions(changes, contract) {
			if !isInstanceKey(tr.key) {
				up.others = append(up.others, tr)
				continue
			}
			up.found = true
			up.before = executableOf(tr.beforeEntry)
			up.after = executableOf(tr.afterEntry)
			if tr.beforeUnknown {
				up.before = up.after
			}
		}
	}) {
		return contractUpgrade{}, false
	}
	return up, true
}

// executableOf reads the executable of a contract instance entry. It calls
// generated accessors, so it must run behind guard.
func executableOf(e *xdr.LedgerEntry) *executable {
	v := entryValue(e)
	if v == nil {
		return nil
	}
	instance, ok := v.GetInstance()
	if !ok {
		return &executable{kind: "a value that is not a contract instance"}
	}
	exec := instance.Executable
	switch exec.Type {
	case xdr.ContractExecutableTypeContractExecutableWasm:
		if exec.WasmHash == nil {
			return &executable{kind: "wasm (no hash)"}
		}
		return &executable{wasm: true, hash: [32]byte(*exec.WasmHash)}
	case xdr.ContractExecutableTypeContractExecutableStellarAsset:
		return &executable{kind: "the Stellar Asset Contract (no WASM)"}
	default:
		return &executable{kind: exec.Type.String()}
	}
}
