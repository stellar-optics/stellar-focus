package focus

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"reflect"
	"strings"

	rpcproto "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/simulate"
)

// AssertNoFootprintConflicts asserts that the given Soroban transactions have no resource
// footprint collisions (ReadWrite or WriteWrite) that would prevent concurrent execution in the same ledger.
//
// txs is a slice of transaction envelopes, each in any Value form: a
// []xdr.TransactionEnvelope as before, or a []string of base64 envelopes read
// from fixtures, a [][]byte, or a []focus.Value mixing the forms.
func AssertNoFootprintConflicts(t TB, txs Value) bool {
	t.Helper()
	const assertion = "AssertNoFootprintConflicts"

	envelopes, err := envelopesFrom(txs)
	if err != nil {
		t.Errorf("%s: transactions could not be read: %v", assertion, err)
		return false
	}
	conflicts := simulate.DetectFootprintConflicts(envelopes)
	if len(conflicts) == 0 {
		return true
	}

	var b strings.Builder
	fmt.Fprintf(&b, "AssertNoFootprintConflicts: found %d footprint conflict(s) across %d transaction(s):\n\n",
		len(conflicts), len(envelopes))
	for i, c := range conflicts {
		raw, err := c.Key.MarshalBinary()
		var keyB64 string
		if err != nil {
			keyB64 = "<invalid-key>"
		} else {
			keyB64 = base64.StdEncoding.EncodeToString(raw)
		}
		fmt.Fprintf(&b, "  [%d] tx %d and tx %d: %s conflict on key %s (%s)\n",
			i, c.TxAIndex, c.TxBIndex, c.ConflictType, describeLedgerKey(c.Key), keyB64)
	}
	t.Errorf("%s", strings.TrimRight(b.String(), "\n"))
	return false
}

// AssertSimulationResourcesWithin checks that the resources a Soroban
// simulation reported stay within the given budgets.
//
// simResponse accepts either the transaction data a simulation produced — an
// xdr.SorobanTransactionData in any documented Value form — or the SDK's
// protocol.SimulateTransactionResponse (or its pointer), whose
// TransactionDataXDR is read. A simulation that reported an error, or that
// produced no transaction data, is a failure: there is nothing to check, and
// silently passing would make the assertion worthless. Nothing here touches
// the network; the response is data the caller already holds.
//
// maxCPU bounds the CPU instructions the invocation declared. maxMem bounds
// the total ledger bytes it may read from and write to; Soroban's memory
// metering is not part of the transaction data, so ledger I/O is the memory
// budget a submitted transaction actually commits to. Both budgets are checked
// independently, and a failure reports each side and the footprint, so an
// overrun says which resource grew and what the transaction touches.
func AssertSimulationResourcesWithin(t TB, simResponse Value, maxCPU, maxMem uint32) bool {
	t.Helper()

	resources, ok := simulationResources(t, "AssertSimulationResourcesWithin", simResponse)
	if !ok {
		return false
	}

	cpu := uint32(resources.Instructions)
	ledgerBytes := uint64(resources.DiskReadBytes) + uint64(resources.WriteBytes)
	cpuOver := cpu > maxCPU
	memOver := ledgerBytes > uint64(maxMem)

	if !cpuOver && !memOver {
		return true
	}

	var b strings.Builder
	fmt.Fprintf(&b, "AssertSimulationResourcesWithin: simulated resources exceed the budget\n\n")
	fmt.Fprintf(&b, "  CPU instructions  %10d   budget %10d   %s\n",
		cpu, maxCPU, verdict(cpuOver, uint64(cpu)-uint64(maxCPU)))
	fmt.Fprintf(&b, "  ledger bytes      %10d   budget %10d   %s\n",
		ledgerBytes, maxMem, verdict(memOver, ledgerBytes-uint64(maxMem)))
	fmt.Fprintf(&b, "\n  footprint: %d read-only key(s), %d read-write key(s)",
		len(resources.Footprint.ReadOnly), len(resources.Footprint.ReadWrite))
	t.Errorf("%s", b.String())
	return false
}

// verdict reports one budget check, naming the overrun so the reader does not
// have to subtract the two numbers themselves.
func verdict(over bool, excess uint64) string {
	if !over {
		return "ok"
	}
	return fmt.Sprintf("OVER by %d", excess)
}

// simulationResources extracts the declared resources from a simulation
// response or from transaction data directly.
func simulationResources(t TB, assertion string, v Value) (xdr.SorobanResources, bool) {
	switch resp := v.(type) {
	case rpcproto.SimulateTransactionResponse:
		return resourcesFromSimulation(t, assertion, &resp)

	case *rpcproto.SimulateTransactionResponse:
		if resp == nil {
			t.Errorf("%s: simResponse is a nil *protocol.SimulateTransactionResponse", assertion)
			return xdr.SorobanResources{}, false
		}
		return resourcesFromSimulation(t, assertion, resp)

	default:
		return resourcesFromValue(t, assertion, v)
	}
}

// resourcesFromSimulation reads the transaction data out of an RPC response.
func resourcesFromSimulation(t TB, assertion string, resp *rpcproto.SimulateTransactionResponse) (xdr.SorobanResources, bool) {
	if resp.Error != "" {
		t.Errorf("%s: the simulation failed, so there are no resources to check:\n  %s",
			assertion, resp.Error)
		return xdr.SorobanResources{}, false
	}
	if resp.TransactionDataXDR == "" {
		t.Errorf("%s: the simulation response carries no transaction data; "+
			"a successful simulation returns the resources the invocation needs", assertion)
		return xdr.SorobanResources{}, false
	}
	return resourcesFromValue(t, assertion, resp.TransactionDataXDR)
}

// resourcesFromValue coerces transaction data and reads its resources.
func resourcesFromValue(t TB, assertion string, v Value) (xdr.SorobanResources, bool) {
	decoded, ok := resolve(t, assertion, "simResponse", v, "SorobanTransactionData")
	if !ok {
		return xdr.SorobanResources{}, false
	}

	data, ok := decoded.Raw.(*xdr.SorobanTransactionData)
	if !ok {
		t.Errorf("%s: simResponse claims to be a %s but carries no Soroban transaction data",
			assertion, decoded.Type)
		return xdr.SorobanResources{}, false
	}
	return data.Resources, true
}

type simView struct {
	minFee    int64
	hasMinFee bool
	auth      []xdr.SorobanAuthorizationEntry
	restore   bool
	writes    []xdr.LedgerKey
}

func simulationView(t TB, assertion string, v Value) (simView, bool) {
	switch s := v.(type) {
	case *simulate.SimulateResult:
		if s == nil {
			t.Errorf("%s: sim is a nil *simulate.SimulateResult", assertion)
			return simView{}, false
		}
		if s.Error != "" {
			t.Errorf("%s: the simulation failed:\n  %s", assertion, s.Error)
			return simView{}, false
		}
		view := simView{minFee: s.MinResourceFee, hasMinFee: true, auth: append([]xdr.SorobanAuthorizationEntry(nil), s.Auth...), restore: s.RestorePreamble != nil}
		if s.TransactionData != nil {
			view.writes = append([]xdr.LedgerKey(nil), s.TransactionData.Resources.Footprint.ReadWrite...)
		} else if s.Footprint != nil {
			view.writes = append([]xdr.LedgerKey(nil), s.Footprint.ReadWrite...)
		}
		return view, true
	case simulate.SimulateResult:
		return simulationView(t, assertion, &s)
	case *rpcproto.SimulateTransactionResponse:
		if s == nil {
			t.Errorf("%s: sim is a nil *protocol.SimulateTransactionResponse", assertion)
			return simView{}, false
		}
		if s.Error != "" {
			t.Errorf("%s: the simulation failed:\n  %s", assertion, s.Error)
			return simView{}, false
		}
		view := simView{minFee: s.MinResourceFee, hasMinFee: s.MinResourceFee != 0 || s.TransactionDataXDR != "" || len(s.Results) > 0, restore: s.RestorePreamble != nil}
		for i, r := range s.Results {
			if r.AuthXDR == nil {
				continue
			}
			for j, b64 := range *r.AuthXDR {
				var e xdr.SorobanAuthorizationEntry
				if err := xdr.SafeUnmarshalBase64(b64, &e); err != nil {
					t.Errorf("%s: parsing auth[%d][%d]: %v", assertion, i, j, err)
					return simView{}, false
				}
				view.auth = append(view.auth, e)
			}
		}
		if s.TransactionDataXDR != "" {
			raw, err := base64.StdEncoding.DecodeString(s.TransactionDataXDR)
			if err != nil {
				t.Errorf("%s: decoding transaction data: %v", assertion, err)
				return simView{}, false
			}
			var data xdr.SorobanTransactionData
			if _, err := xdr.Unmarshal(bytes.NewReader(raw), &data); err != nil {
				t.Errorf("%s: parsing transaction data: %v", assertion, err)
				return simView{}, false
			}
			view.writes = append([]xdr.LedgerKey(nil), data.Resources.Footprint.ReadWrite...)
		}
		return view, true
	case rpcproto.SimulateTransactionResponse:
		return simulationView(t, assertion, &s)
	case interface {
		SimulationResponse() *rpcproto.SimulateTransactionResponse
	}:
		resp := s.SimulationResponse()
		if resp == nil {
			t.Errorf("%s: simulation capture has no response", assertion)
			return simView{}, false
		}
		return simulationView(t, assertion, resp)
	default:
		t.Errorf("%s: sim has unsupported type %T", assertion, v)
		return simView{}, false
	}
}

func AssertSimulatedAuth(t TB, sim Value, expectedInvoker string, expectedCall ContractCall) bool {
	t.Helper()
	const assertion = "AssertSimulatedAuth"
	view, ok := simulationView(t, assertion, sim)
	if !ok {
		return false
	}
	inv, valid := expectAuthInvoker(t, assertion, expectedInvoker)
	if !valid {
		return false
	}
	call, valid := expectAuthCall(t, assertion, expectedCall)
	if !valid {
		return false
	}
	entries := scanAuthEntries(view.auth)
	scan := authScan{entries: entries}
	if scan.authorized(inv, call) {
		return true
	}
	t.Errorf("%s", authMismatchMessage(assertion, scan, inv, call))
	return false
}

func AssertSimulatedMinResourceFeeBelow(t TB, sim Value, stroops int64) bool {
	t.Helper()
	const assertion = "AssertSimulatedMinResourceFeeBelow"
	view, ok := simulationView(t, assertion, sim)
	if !ok {
		return false
	}
	if !view.hasMinFee {
		t.Errorf("%s: simulation carries no minResourceFee", assertion)
		return false
	}
	if view.minFee < stroops {
		return true
	}
	t.Errorf("%s: minResourceFee %d is not below %d stroops", assertion, view.minFee, stroops)
	return false
}

func AssertRestoreRequired(t TB, sim Value) bool {
	t.Helper()
	const assertion = "AssertRestoreRequired"
	view, ok := simulationView(t, assertion, sim)
	if !ok {
		return false
	}
	if view.restore {
		return true
	}
	t.Errorf("%s: simulation did not require restore (no restorePreamble)", assertion)
	return false
}

func AssertNoRestoreRequired(t TB, sim Value) bool {
	t.Helper()
	const assertion = "AssertNoRestoreRequired"
	view, ok := simulationView(t, assertion, sim)
	if !ok {
		return false
	}
	if !view.restore {
		return true
	}
	t.Errorf("%s: simulation required restore but none was expected", assertion)
	return false
}

func AssertSimulatedWrites(t TB, sim Value, keys ...Value) bool {
	t.Helper()
	const assertion = "AssertSimulatedWrites"
	view, ok := simulationView(t, assertion, sim)
	if !ok {
		return false
	}
	want := make([]ledgerKey, 0, len(keys))
	for i, k := range keys {
		lk, ok := resolveLedgerKeyArg(t, assertion, fmt.Sprintf("keys[%d]", i), k)
		if !ok {
			return false
		}
		want = append(want, lk)
	}
	missing := []string{}
	for _, w := range want {
		found := false
		for _, got := range view.writes {
			gid, err := ledgerKeyID(got)
			if err != nil {
				continue
			}
			if gid == w.keyID {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, w.label)
		}
	}
	if len(missing) == 0 {
		return true
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: simulation is missing expected write key(s):\n", assertion)
	for _, m := range missing {
		fmt.Fprintf(&b, "  - %s\n", m)
	}
	fmt.Fprintf(&b, "\nactual write keys (%d):\n", len(view.writes))
	for _, got := range view.writes {
		fmt.Fprintf(&b, "  - %s\n", describeLedgerKey(got))
	}
	t.Errorf("%s", b.String())
	return false
}

func scanAuthEntries(entries []xdr.SorobanAuthorizationEntry) []authEntry {
	out := make([]authEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, buildAuthEntry(e, authInvoker{}, false))
	}
	return out
}

// envelopesFrom reads a slice of transaction envelopes, each in any Value
// form. A []byte is raw XDR for one value, not a list, so it is refused here
// rather than read as a list of bytes.
func envelopesFrom(v Value) ([]xdr.TransactionEnvelope, error) {
	switch list := v.(type) {
	case nil:
		return nil, fmt.Errorf("value is nil; pass a slice of transaction envelopes")
	case []xdr.TransactionEnvelope:
		return list, nil
	case []byte:
		return nil, fmt.Errorf("value is a single []byte; pass a slice of transaction envelopes")
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, fmt.Errorf("value is a %T; pass a slice of transaction envelopes", v)
	}
	out := make([]xdr.TransactionEnvelope, 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		env, err := xdrAs[xdr.TransactionEnvelope](rv.Index(i).Interface(), "TransactionEnvelope")
		if err != nil {
			return nil, fmt.Errorf("transaction %d: %w", i, err)
		}
		out = append(out, env)
	}
	return out, nil
}
