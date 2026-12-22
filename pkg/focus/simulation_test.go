package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
	rpcproto "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
	"github.com/stellar-optics/stellar-focus/pkg/simulate"
)

// accountKeys builds n account ledger keys, for filling a footprint.
func accountKeys(t *testing.T, n int) []xdr.LedgerKey {
	t.Helper()

	keys := make([]xdr.LedgerKey, 0, n)
	for i := 0; i < n; i++ {
		keys = append(keys, xdr.LedgerKey{
			Type:    xdr.LedgerEntryTypeAccount,
			Account: &xdr.LedgerKeyAccount{AccountId: mustAccountID(t, testSource)},
		})
	}
	return keys
}

// sorobanTransactionData builds the transaction data a simulation returns,
// declaring the given resource usage.
func sorobanTransactionData(t *testing.T, instructions, diskRead, write uint32, readOnly, readWrite int) xdr.SorobanTransactionData {
	t.Helper()

	return xdr.SorobanTransactionData{
		Resources: xdr.SorobanResources{
			Footprint: xdr.LedgerFootprint{
				ReadOnly:  accountKeys(t, readOnly),
				ReadWrite: accountKeys(t, readWrite),
			},
			Instructions:  xdr.Uint32(instructions),
			DiskReadBytes: xdr.Uint32(diskRead),
			WriteBytes:    xdr.Uint32(write),
		},
		ResourceFee: xdr.Int64(1_000),
	}
}

func TestAssertSimulationResourcesWithinPasses(t *testing.T) {
	t.Parallel()

	data := sorobanTransactionData(t, 1_000, 2_000, 1_000, 2, 1)
	b64 := mustMarshal(t, data)
	raw, err := data.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary: %v", err)
	}

	tests := []struct {
		name   string
		sim    focus.Value
		maxCPU uint32
		maxMem uint32
	}{
		{"within both budgets", b64, 2_000, 5_000},
		{"exactly on both budgets", b64, 1_000, 3_000},
		{"raw bytes", raw, 2_000, 5_000},
		{"xdr value", data, 2_000, 5_000},
		{"xdr pointer", &data, 2_000, 5_000},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if !focus.AssertSimulationResourcesWithin(tb, tc.sim, tc.maxCPU, tc.maxMem) {
				t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
			}
		})
	}
}

func TestAssertSimulationResourcesWithinAcceptsLensValue(t *testing.T) {
	t.Parallel()

	data := sorobanTransactionData(t, 1_000, 2_000, 1_000, 1, 0)
	_, decoded, err := focus.Encode(data, "SorobanTransactionData")
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	tb := focustest.New()
	if !focus.AssertSimulationResourcesWithin(tb, decoded, 2_000, 5_000) {
		t.Errorf("a decoded *lens.Value was not accepted:\n%s", tb.Output())
	}
}

// TestAssertSimulationResourcesWithinFailureMessage checks that an overrun
// names which budget was exceeded, by how much, and what the transaction
// touches — the three things a resource regression report needs.
func TestAssertSimulationResourcesWithinFailureMessage(t *testing.T) {
	t.Parallel()

	data := sorobanTransactionData(t, 1_500, 40_000, 5_000, 3, 2)

	t.Run("CPU overrun", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertSimulationResourcesWithin(tb, data, 1_000, 100_000) {
			t.Fatal("assertion passed with an exceeded CPU budget")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, want := range []string{
			"AssertSimulationResourcesWithin",
			"CPU instructions",
			"1500",
			"budget       1000",
			"OVER by 500",
			"3 read-only",
			"2 read-write",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})

	t.Run("memory overrun", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertSimulationResourcesWithin(tb, data, 10_000, 10_000) {
			t.Fatal("assertion passed with an exceeded ledger byte budget")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, want := range []string{
			"ledger bytes",
			"45000",
			"OVER by 35000",
			"CPU instructions",
			"ok",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})
}

func TestAssertSimulationResourcesWithinRPCResponse(t *testing.T) {
	t.Parallel()

	data := sorobanTransactionData(t, 1_000, 2_000, 1_000, 1, 1)
	ok := rpcproto.SimulateTransactionResponse{TransactionDataXDR: mustMarshal(t, data)}

	t.Run("value response", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if !focus.AssertSimulationResourcesWithin(tb, ok, 2_000, 5_000) {
			t.Errorf("a successful response was not accepted:\n%s", tb.Output())
		}
	})

	t.Run("pointer response", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if !focus.AssertSimulationResourcesWithin(tb, &ok, 2_000, 5_000) {
			t.Errorf("a *response was not accepted:\n%s", tb.Output())
		}
	})
}

func TestAssertSimulationResourcesWithinResponseProblems(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		sim      focus.Value
		contains []string
	}{
		{
			name:     "simulation error",
			sim:      rpcproto.SimulateTransactionResponse{Error: "host invocation failed"},
			contains: []string{"simulation failed", "host invocation failed"},
		},
		{
			name:     "no transaction data",
			sim:      rpcproto.SimulateTransactionResponse{},
			contains: []string{"carries no transaction data"},
		},
		{
			name:     "malformed transaction data",
			sim:      rpcproto.SimulateTransactionResponse{TransactionDataXDR: "!!!not xdr!!!"},
			contains: []string{"simResponse", "could not be read"},
		},
		{
			name:     "nil pointer response",
			sim:      (*rpcproto.SimulateTransactionResponse)(nil),
			contains: []string{"nil *protocol.SimulateTransactionResponse"},
		},
		{
			name:     "unsupported input",
			sim:      42,
			contains: []string{"unsupported type"},
		},
		{
			// A *lens.Value whose type name says one thing but whose raw
			// value is another must be diagnosed, not panic on the cast.
			name:     "lens value with the wrong shape",
			sim:      &lens.Value{Type: "SorobanTransactionData", Raw: "not xdr"},
			contains: []string{"claims to be a SorobanTransactionData", "no Soroban transaction data"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if focus.AssertSimulationResourcesWithin(tb, tc.sim, 1_000, 1_000) {
				t.Fatal("assertion passed when it should have failed")
			}
			msg, err := tb.Message()
			if err != nil {
				t.Fatalf("%v", err)
			}
			for _, want := range tc.contains {
				if !strings.Contains(msg, want) {
					t.Errorf("message does not contain %q:\n%s", want, msg)
				}
			}
		})
	}
}

// TestPreflightSimulationAssertions covers the assertions that read the result
// of a preflight simulation: a simulation the host rejected, a return value
// that is not the one expected, and an instruction budget that was blown.

func TestAssertSimulatedAuthFeeRestoreAndWrites(t *testing.T) {
	contractID := xdr.Hash{9, 9, 9}
	contractIDBytes := contractID[:]
	contractStr, _ := strkey.Encode(strkey.VersionByteContract, contractIDBytes)
	fn := xdr.ScSymbol("transfer")
	contract := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: (*xdr.ContractId)(&contractID)}
	invoke := xdr.InvokeContractArgs{ContractAddress: contract, FunctionName: fn}
	body := xdr.SorobanAuthorizedInvocation{Function: xdr.SorobanAuthorizedFunction{Type: xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeContractFn, ContractFn: &invoke}}
	root := xdr.SorobanAuthorizationEntry{RootInvocation: body}
	addr := mustAccountID(t, testSource)
	scAddr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &addr}
	root.Credentials = xdr.SorobanCredentials{Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress, Address: &xdr.SorobanAddressCredentials{Address: scAddr, Nonce: 1, SignatureExpirationLedger: 2, Signature: xdr.ScVal{Type: xdr.ScValTypeScvVoid}}}

	lk := xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{AccountId: mustAccountID(t, testSource)}}
	fp := xdr.LedgerFootprint{ReadWrite: []xdr.LedgerKey{lk}}
	td := xdr.SorobanTransactionData{Resources: xdr.SorobanResources{Footprint: fp}}
	sim := &simulate.SimulateResult{MinResourceFee: 123, Auth: []xdr.SorobanAuthorizationEntry{root}, TransactionData: &td, Footprint: &fp}

	tb := focustest.New()
	if !focus.AssertSimulatedMinResourceFeeBelow(tb, sim, 124) {
		t.Fatalf("min fee: %s", tb.Output())
	}
	tb = focustest.New()
	if focus.AssertSimulatedMinResourceFeeBelow(tb, sim, 123) {
		t.Fatal("expected fail")
	}
	tb = focustest.New()
	if !focus.AssertNoRestoreRequired(tb, sim) {
		t.Fatalf("no restore: %s", tb.Output())
	}
	sim2 := *sim
	sim2.RestorePreamble = &simulate.RestorePreamble{MinResourceFee: 1}
	tb = focustest.New()
	if !focus.AssertRestoreRequired(tb, &sim2) {
		t.Fatalf("restore: %s", tb.Output())
	}
	tb = focustest.New()
	if !focus.AssertSimulatedAuth(tb, &simulate.SimulateResult{Auth: []xdr.SorobanAuthorizationEntry{root}, MinResourceFee: 1}, testSource, focus.ContractCall{Contract: contractStr, Function: "transfer"}) {
		t.Fatalf("auth: %s", tb.Output())
	}
	tb = focustest.New()
	if !focus.AssertSimulatedWrites(tb, &simulate.SimulateResult{MinResourceFee: 1, Footprint: &fp, TransactionData: &td}, lk) {
		t.Fatalf("writes: %s", tb.Output())
	}
}

func TestPreflightSimulationAssertions(t *testing.T) {
	t.Parallel()

	rejected := &simulate.SimulateResult{Error: "HostError: Error(Contract, #1)"}
	ran := &simulate.SimulateResult{Instructions: 1000}

	returnsSeven := xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: u32ptr(7)}

	t.Run("succeeded", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if !focus.AssertSimulationSucceeded(tb, ran) {
			t.Errorf("a simulation that ran was reported as failed:\n%s", tb.Output())
		}
	})

	t.Run("rejected", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertSimulationSucceeded(tb, rejected) {
			t.Fatal("a rejected simulation was reported as successful")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !strings.Contains(msg, "Error(Contract, #1)") {
			t.Errorf("the rejection message was lost:\n%s", msg)
		}
	})

	t.Run("return value", func(t *testing.T) {
		t.Parallel()

		result := &simulate.SimulateResult{ReturnValue: &returnsSeven}
		tb := focustest.New()
		if !focus.AssertSimulatedReturnValue(tb, result, returnsSeven) {
			t.Errorf("the return value did not match:\n%s", tb.Output())
		}
	})

	t.Run("wrong return value", func(t *testing.T) {
		t.Parallel()

		result := &simulate.SimulateResult{ReturnValue: &returnsSeven}
		tb := focustest.New()
		if focus.AssertSimulatedReturnValue(tb, result, xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: u32ptr(9)}) {
			t.Fatal("the assertion passed with the wrong return value")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !strings.Contains(msg, "u32(7)") || !strings.Contains(msg, "u32(9)") {
			t.Errorf("the message does not show both values:\n%s", msg)
		}
	})

	t.Run("no return value", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertSimulatedReturnValue(tb, &simulate.SimulateResult{}, returnsSeven) {
			t.Fatal("the assertion passed for a simulation that returned nothing")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "no value") {
			t.Errorf("the message does not explain the mistake:\n%s", msg)
		}
	})

	t.Run("instructions below the budget", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if !focus.AssertInstructionsBelow(tb, ran, 2_000) {
			t.Errorf("a simulation within budget was reported as over it:\n%s", tb.Output())
		}
	})

	t.Run("instructions over the budget", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertInstructionsBelow(tb, ran, 500) {
			t.Fatal("the assertion passed for a simulation over budget")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !strings.Contains(msg, "1000") || !strings.Contains(msg, "500") {
			t.Errorf("the message does not show the usage and the limit:\n%s", msg)
		}
	})
}

func TestAssertNoFootprintConflicts(t *testing.T) {
	t.Parallel()

	makeEnvelope := func(readOnly, readWrite []xdr.LedgerKey) xdr.TransactionEnvelope {
		return xdr.TransactionEnvelope{
			Type: xdr.EnvelopeTypeEnvelopeTypeTx,
			V1: &xdr.TransactionV1Envelope{
				Tx: xdr.Transaction{
					Ext: xdr.TransactionExt{
						V: 1,
						SorobanData: &xdr.SorobanTransactionData{
							Resources: xdr.SorobanResources{
								Footprint: xdr.LedgerFootprint{
									ReadOnly:  readOnly,
									ReadWrite: readWrite,
								},
							},
						},
					},
				},
			},
		}
	}

	key1 := xdr.LedgerKey{
		Type: xdr.LedgerEntryTypeContractCode,
		ContractCode: &xdr.LedgerKeyContractCode{
			Hash: xdr.Hash{1},
		},
	}
	key2 := xdr.LedgerKey{
		Type: xdr.LedgerEntryTypeContractCode,
		ContractCode: &xdr.LedgerKeyContractCode{
			Hash: xdr.Hash{2},
		},
	}

	t.Run("passing when no conflicts", func(t *testing.T) {
		tb := focustest.New()
		tx1 := makeEnvelope([]xdr.LedgerKey{key1}, nil)
		tx2 := makeEnvelope([]xdr.LedgerKey{key2}, nil)

		if !focus.AssertNoFootprintConflicts(tb, []xdr.TransactionEnvelope{tx1, tx2}) {
			t.Fatalf("expected pass, got failure:\n%s", tb.Output())
		}
	})

	t.Run("failing when conflict exists", func(t *testing.T) {
		tb := focustest.New()
		tx1 := makeEnvelope(nil, []xdr.LedgerKey{key1})
		tx2 := makeEnvelope([]xdr.LedgerKey{key1}, nil)

		if focus.AssertNoFootprintConflicts(tb, []xdr.TransactionEnvelope{tx1, tx2}) {
			t.Fatal("expected failure on conflict, got pass")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !strings.Contains(msg, "ReadWrite conflict") {
			t.Errorf("message does not mention ReadWrite conflict:\n%s", msg)
		}
	})
}
