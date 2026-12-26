package focus_test

import (
	"strings"
	"testing"

	rpcproto "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// eventWithTopics builds a contract event carrying the given symbol topics
// and a u32 payload.
//
// The sequence assertions are about order, so the events of a test have to be
// told apart: distinct topics and distinct payloads do that.
func eventWithTopics(tb testing.TB, data uint32, topics ...string) xdr.ContractEvent {
	tb.Helper()

	event := contractEvent(tb, topics[0], data)
	body, ok := event.Body.GetV0()
	if !ok {
		tb.Fatal("the event has no V0 body")
	}
	body.Topics = body.Topics[:0]
	for _, topic := range topics {
		sym := xdr.ScSymbol(topic)
		body.Topics = append(body.Topics, xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym})
	}
	return event
}

// sorobanEnvelope builds an envelope carrying Soroban transaction data with
// the given resource limits and resource fee.
func sorobanEnvelope(
	tb testing.TB, instructions, readBytes, writeBytes uint32, resourceFee int64,
) xdr.TransactionEnvelope {
	tb.Helper()

	env := envelopeValue(tb)
	env.V1.Tx.Ext = xdr.TransactionExt{
		V: 1,
		SorobanData: &xdr.SorobanTransactionData{
			Ext: xdr.SorobanTransactionDataExt{V: 0},
			Resources: xdr.SorobanResources{
				Footprint:     xdr.LedgerFootprint{},
				Instructions:  xdr.Uint32(instructions),
				DiskReadBytes: xdr.Uint32(readBytes),
				WriteBytes:    xdr.Uint32(writeBytes),
			},
			ResourceFee: xdr.Int64(resourceFee),
		},
	}
	return env
}

func TestAssertEventsEqualPasses(t *testing.T) {
	t.Parallel()

	meta := buildSorobanMeta(t,
		eventWithTopics(t, 1, "init"),
		eventWithTopics(t, 2, "deposit"),
		eventWithTopics(t, 3, "audit"),
	)

	tests := []struct {
		name string
		want []focus.Event
		opts []focus.EventOption
	}{
		{
			name: "the whole sequence",
			want: []focus.Event{
				{Topics: []any{"init"}, Data: scU32(1)},
				{Topics: []any{"deposit"}, Data: scU32(2)},
				{Topics: []any{"audit"}, Data: scU32(3)},
			},
		},
		{
			name: "a nil topic matches any topic",
			want: []focus.Event{
				{Topics: []any{"init"}},
				{Topics: []any{nil}, Data: scU32(2)},
				{Topics: []any{"audit"}},
			},
		},
		{
			name: "a matcher with no fields matches anything",
			want: []focus.Event{{}, {}, {}},
		},
		{
			name: "the payload can be ignored",
			want: []focus.Event{
				{Topics: []any{"init"}, Data: scU32(99)},
				{Topics: []any{"deposit"}, Data: scU32(99)},
				{Topics: []any{"audit"}, Data: scU32(99)},
			},
			opts: []focus.EventOption{focus.IgnoreEventData()},
		},
		{
			name: "the topics can be ignored",
			want: []focus.Event{
				{Topics: []any{"init"}, Data: scU32(1)},
				{Topics: []any{"deposit"}, Data: scU32(2)},
				{Topics: []any{"audit"}, Data: scU32(3)},
			},
			opts: []focus.EventOption{focus.IgnoreEventTopics()},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if !focus.AssertEventsEqual(tb, meta, tc.want, tc.opts...) {
				t.Errorf("the sequence did not match:\n%s", tb.Output())
			}
		})
	}
}

// TestAssertEventsEqualOnAnEmptySequence checks the boundary case: a
// transaction that emitted nothing matches an empty list, and one that
// emitted something does not.
func TestAssertEventsEqualOnAnEmptySequence(t *testing.T) {
	t.Parallel()

	empty := buildSorobanMeta(t)

	tb := focustest.New()
	if !focus.AssertEventsEqual(tb, empty, nil) {
		t.Errorf("an empty sequence did not match:\n%s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertEventsEqual(tb, empty, []focus.Event{{Topics: []any{"init"}}}) {
		t.Error("a transaction with no events matched a wanted event")
	}
}

// TestAssertEventsEqualV4 checks that protocol 23 operation-level events are
// read like V3 Soroban events, while transaction-level fee events stay out of
// the contract event list.
func TestAssertEventsEqualV4(t *testing.T) {
	t.Parallel()

	meta := mustMarshal(t, xdr.TransactionMeta{
		V: 4,
		V4: &xdr.TransactionMetaV4{
			Operations: []xdr.OperationMetaV2{
				{Events: []xdr.ContractEvent{eventWithTopics(t, 1, "init")}},
				{Events: []xdr.ContractEvent{eventWithTopics(t, 2, "deposit")}},
			},
			Events: []xdr.TransactionEvent{{
				Stage: xdr.TransactionEventStageTransactionEventStageBeforeAllTxs,
				Event: eventWithTopics(t, 100, "fee"),
			}},
		},
	})

	tb := focustest.New()
	want := []focus.Event{
		{Topics: []any{"init"}, Data: scU32(1)},
		{Topics: []any{"deposit"}, Data: scU32(2)},
	}
	if !focus.AssertEventsEqual(tb, meta, want) {
		t.Errorf("V4 operation events did not match:\n%s", tb.Output())
	}
	if !focus.AssertEventCount(tb, meta, 2) {
		t.Errorf("V4 operation event count did not match:\n%s", tb.Output())
	}
}

// TestAssertEventsEqualFailures is the point of the assertion: the events are
// all there, but the sequence is not the one that was expected, and the
// failure says which event deviated and shows both sides of it.
func TestAssertEventsEqualFailures(t *testing.T) {
	t.Parallel()

	meta := buildSorobanMeta(t,
		eventWithTopics(t, 1, "init"),
		eventWithTopics(t, 2, "deposit"),
		eventWithTopics(t, 3, "audit"),
	)

	tests := []struct {
		name     string
		want     []focus.Event
		opts     []focus.EventOption
		contains []string
	}{
		{
			name: "too many events wanted",
			want: []focus.Event{
				{Topics: []any{"init"}},
				{Topics: []any{"deposit"}},
			},
			contains: []string{"AssertEventsEqual", "meta has 3 event(s), want 2", `"init"`, `"audit"`},
		},
		{
			name: "too few events wanted",
			want: []focus.Event{
				{Topics: []any{"init"}},
				{Topics: []any{"deposit"}},
				{Topics: []any{"audit"}},
				{Topics: []any{"close"}},
			},
			contains: []string{"meta has 3 event(s), want 4"},
		},
		{
			name: "the events are in the wrong order",
			want: []focus.Event{
				{Topics: []any{"init"}},
				{Topics: []any{"audit"}},
				{Topics: []any{"deposit"}},
			},
			contains: []string{
				"event 1 of 3 does not match",
				"actual:", `"deposit"`,
				"expected:", `"audit"`,
			},
		},
		{
			name: "an event is missing",
			want: []focus.Event{
				{Topics: []any{"init"}},
				{Topics: []any{"transfer"}},
				{Topics: []any{"audit"}},
			},
			contains: []string{"event 1 of 3 does not match", `"deposit"`, `"transfer"`},
		},
		{
			name: "the payload differs",
			want: []focus.Event{
				{Topics: []any{"init"}, Data: scU32(1)},
				{Topics: []any{"deposit"}, Data: scU32(99)},
				{Topics: []any{"audit"}, Data: scU32(3)},
			},
			contains: []string{"event 1 of 3 does not match", "u32(2)", "u32(99)"},
		},
		{
			name: "an ignored field is not what failed",
			want: []focus.Event{
				{Topics: []any{"init"}},
				{Topics: []any{"withdraw"}, Data: scU32(99)},
				{Topics: []any{"audit"}},
			},
			opts:     []focus.EventOption{focus.IgnoreEventData()},
			contains: []string{"data ignored by option"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if focus.AssertEventsEqual(tb, meta, tc.want, tc.opts...) {
				t.Fatal("the assertion passed when the sequence did not match")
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

// TestAssertEventsEqualShowsBothSides checks the shape of the diagnostic: the
// event that was emitted and the event that was wanted are printed beside
// each other, so a reader does not have to hold two descriptions in their
// head to see what differs.
func TestAssertEventsEqualShowsBothSides(t *testing.T) {
	t.Parallel()

	meta := buildSorobanMeta(t,
		eventWithTopics(t, 1, "init"),
		eventWithTopics(t, 2, "deposit", "GCJNHFXJEQEY54NPKU4DBMT5WOBJUHMYSFBDAQF4OMTEGJN4BQU7ZST6"),
	)

	tb := focustest.New()
	focus.AssertEventsEqual(tb, meta, []focus.Event{
		{Topics: []any{"init"}},
		{Topics: []any{"withdraw", nil}},
	})
	msg, _ := tb.Message()

	lines := strings.Split(msg, "\n")
	var actual, expected string
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "  actual:"):
			actual = line
		case strings.HasPrefix(line, "  expected:"):
			expected = line
		}
	}
	if actual == "" || expected == "" {
		t.Fatalf("the failure does not show both sides:\n%s", msg)
	}
	if !strings.Contains(actual, `"deposit"`) {
		t.Errorf("the actual event is not shown:\n%s", msg)
	}
	if !strings.Contains(expected, `"withdraw"`) {
		t.Errorf("the wanted event is not shown:\n%s", msg)
	}
	// The wildcard topic is named as such rather than left out.
	if !strings.Contains(expected, "*") {
		t.Errorf("the wildcard topic is not named:\n%s", msg)
	}
	// A field the matcher left open is shown as a wildcard, so the two sides
	// line up and the reader can see the payload was not what failed.
	if !strings.Contains(expected, "data *") {
		t.Errorf("the open payload is not shown as a wildcard:\n%s", msg)
	}
}

func TestAssertSorobanResources(t *testing.T) {
	t.Parallel()

	env := sorobanEnvelope(t, 1000, 200, 300, 100_000_000)

	t.Run("within the budget", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if !focus.AssertSorobanResources(tb, env, 1000, 200, 300) {
			t.Errorf("the resources were reported as over budget:\n%s", tb.Output())
		}
	})

	t.Run("a zero budget is not checked", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if !focus.AssertSorobanResources(tb, env, 0, 0, 0) {
			t.Errorf("an unchecked dimension was reported:\n%s", tb.Output())
		}
	})

	t.Run("the instructions are over budget", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertSorobanResources(tb, env, 999, 200, 300) {
			t.Fatal("the assertion passed with the instructions over budget")
		}
		msg, _ := tb.Message()
		for _, want := range []string{"AssertSorobanResources", "CPU instructions are 1000, budget is 999"} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})

	t.Run("every dimension over budget is named", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		focus.AssertSorobanResources(tb, env, 1, 1, 1)
		msg, _ := tb.Message()
		for _, want := range []string{
			"CPU instructions are 1000, budget is 1",
			"read bytes are 200, budget is 1",
			"write bytes are 300, budget is 1",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})

	t.Run("the limits are shown", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		focus.AssertSorobanResources(tb, env, 1, 200, 300)
		msg, _ := tb.Message()
		if !strings.Contains(msg, "1000 CPU instructions") {
			t.Errorf("the message does not show the limits the transaction asked for:\n%s", msg)
		}
	})

	t.Run("a transaction with no Soroban data", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertSorobanResources(tb, buildEnvelope(t), 1, 1, 1) {
			t.Fatal("the assertion passed on a transaction with no Soroban data")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "no Soroban data") {
			t.Errorf("the message does not explain the mistake:\n%s", msg)
		}
	})
}

func TestAssertInvokeHostFunctionArgs(t *testing.T) {
	t.Parallel()

	var contractID xdr.ContractId
	for i := range contractID {
		contractID[i] = byte(i + 1)
	}
	contractAddress := strkey.MustEncode(strkey.VersionByteContract, contractID[:])
	makeOperation := func(t *testing.T, args ...xdr.ScVal) xdr.Operation {
		t.Helper()
		return xdr.Operation{Body: xdr.OperationBody{
			Type: xdr.OperationTypeInvokeHostFunction,
			InvokeHostFunctionOp: &xdr.InvokeHostFunctionOp{HostFunction: xdr.HostFunction{
				Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
				InvokeContract: &xdr.InvokeContractArgs{
					ContractAddress: xdr.ScAddress{
						Type:       xdr.ScAddressTypeScAddressTypeContract,
						ContractId: &contractID,
					},
					FunctionName: "run",
					Args:         args,
				},
			}},
		}}
	}
	makeValues := func(t *testing.T) []xdr.ScVal {
		t.Helper()
		values := make([]xdr.ScVal, 4)
		var err error
		values[0], err = xdr.NewScVal(xdr.ScValTypeScvU64, xdr.Uint64(17))
		if err != nil {
			t.Fatal(err)
		}
		values[1], err = xdr.NewScVal(xdr.ScValTypeScvString, xdr.ScString("hello"))
		if err != nil {
			t.Fatal(err)
		}
		values[2], err = xdr.NewScVal(xdr.ScValTypeScvBytes, xdr.ScBytes{1, 2})
		if err != nil {
			t.Fatal(err)
		}
		values[3], err = xdr.NewScVal(xdr.ScValTypeScvBool, true)
		if err != nil {
			t.Fatal(err)
		}
		return values
	}

	t.Run("coerces Go argument types", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		op := makeOperation(t, makeValues(t)...)
		want := []any{uint64(17), "hello", []byte{1, 2}, true}
		if !focus.AssertInvokeHostFunctionArgs(tb, op, contractAddress, "run", want) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
		require.InvokeHostFunctionArgs(t, op, contractAddress, "run", want)
	})

	t.Run("reports contract and function mismatches", func(t *testing.T) {
		t.Parallel()
		op := makeOperation(t, makeValues(t)...)
		for _, tc := range []struct {
			contract, function, message string
		}{
			{strkey.MustEncode(strkey.VersionByteContract, make([]byte, len(contractID))), "run", "contract ID is"},
			{contractAddress, "other", `function is "run", want "other"`},
		} {
			tb := focustest.New()
			if focus.AssertInvokeHostFunctionArgs(tb, op, tc.contract, tc.function, []any{uint64(17), "hello", []byte{1, 2}, true}) {
				t.Fatal("assertion passed for a mismatch")
			}
			if !strings.Contains(tb.Output(), tc.message) {
				t.Errorf("message does not contain %q:\n%s", tc.message, tb.Output())
			}
		}
	})

	t.Run("reports the mismatched argument index and values", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		op := makeOperation(t, makeValues(t)...)
		if focus.AssertInvokeHostFunctionArgs(tb, op, contractAddress, "run", []any{uint64(17), "hello", []byte{9}, true}) {
			t.Fatal("assertion passed with a mismatched argument")
		}
		for _, want := range []string{"argument 2 differs", "want:", "got:"} {
			if !strings.Contains(tb.Output(), want) {
				t.Errorf("message does not contain %q:\n%s", want, tb.Output())
			}
		}
	})
}

func TestAssertResourceFee(t *testing.T) {
	t.Parallel()

	env := sorobanEnvelope(t, 1000, 200, 300, 100_000_000)

	t.Run("the fee matches", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if !focus.AssertResourceFee(tb, env, 100_000_000) {
			t.Errorf("the resource fee did not match:\n%s", tb.Output())
		}
	})

	t.Run("the fee differs", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertResourceFee(tb, env, 50_000_000) {
			t.Fatal("the assertion passed with the wrong resource fee")
		}
		msg, _ := tb.Message()
		for _, want := range []string{
			"AssertResourceFee",
			"resource fee is 100000000 (10.0000000 XLM)",
			"want 50000000 (5.0000000 XLM)",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})

	t.Run("a transaction with no Soroban data", func(t *testing.T) {
		t.Parallel()

		tb := focustest.New()
		if focus.AssertResourceFee(tb, buildEnvelope(t), 1) {
			t.Fatal("the assertion passed on a transaction with no Soroban data")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "no Soroban data") {
			t.Errorf("the message does not explain the mistake:\n%s", msg)
		}
	})
}

// storageErrorVal is the payload of a host error for a contract that read a
// key that is not there: the storage category with the host's missing-value
// code.
func storageErrorVal() xdr.ScVal {
	code := xdr.ScErrorCodeScecMissingValue
	err := xdr.ScError{Type: xdr.ScErrorTypeSceStorage, Code: &code}
	return xdr.ScVal{Type: xdr.ScValTypeScvError, Error: &err}
}

// errorReturnMeta wraps an error return value in the version 3 meta a
// Soroban transaction produces.
func errorReturnMeta(t *testing.T, value xdr.ScVal) string {
	t.Helper()
	return mustMarshal(t, xdr.TransactionMeta{
		V: 3,
		V3: &xdr.TransactionMetaV3{
			SorobanMeta: &xdr.SorobanTransactionMeta{ReturnValue: value},
		},
	})
}

// errorReturnMetaV4 wraps an error return value in the version 4 meta newer
// protocols produce, where the return value is optional.
func errorReturnMetaV4(t *testing.T, value xdr.ScVal) string {
	t.Helper()
	return mustMarshal(t, xdr.TransactionMeta{
		V: 4,
		V4: &xdr.TransactionMetaV4{
			SorobanMeta: &xdr.SorobanTransactionMetaV2{ReturnValue: &value},
		},
	})
}

// errorResponse is the RPC getTransaction response for a call that died with
// the given error, with the host's account of it flattened into
// diagnosticEventsXdr as the endpoint returns it.
func errorResponse(t *testing.T, value xdr.ScVal) rpcproto.GetTransactionResponse {
	t.Helper()

	return rpcproto.GetTransactionResponse{
		TransactionDetails: rpcproto.TransactionDetails{
			Status:              "FAILED",
			ResultXDR:           fixture(t, "tx_failed.res"),
			DiagnosticEventsXDR: []string{mustMarshal(t, errorEvent(value))},
		},
	}
}

// TestAssertContractErrorPasses covers the carriers an error can arrive in
// and the two places a meta records it: the Soroban return value and the
// host's error diagnostic.
func TestAssertContractErrorPasses(t *testing.T) {
	t.Parallel()

	contractError := errorReturnMeta(t, hostErrorVal(101))
	storageError := errorReturnMeta(t, storageErrorVal())

	trappedMeta := diagnosticMeta(t, pinChanges(t, testDiagnosticLedger),
		fnCall("transfer", false),
		errorEvent(hostErrorVal(4)))

	trappedStorageMeta := diagnosticMeta(t, pinChanges(t, testDiagnosticLedger),
		fnCall("withdraw", false),
		errorEvent(storageErrorVal()))

	response := errorResponse(t, hostErrorVal(4))

	tests := []struct {
		name  string
		value focus.Value
		want  xdr.ScErrorType
		code  uint32
	}{
		{
			name:  "contract error in the return value",
			value: contractError,
			want:  xdr.ScErrorTypeSceContract,
			code:  101,
		},
		{
			name:  "host error in the return value",
			value: storageError,
			want:  xdr.ScErrorTypeSceStorage,
			code:  uint32(xdr.ScErrorCodeScecMissingValue),
		},
		{
			name:  "contract error in the diagnostics",
			value: trappedMeta,
			want:  xdr.ScErrorTypeSceContract,
			code:  4,
		},
		{
			name:  "host error in the diagnostics",
			value: trappedStorageMeta,
			want:  xdr.ScErrorTypeSceStorage,
			code:  uint32(xdr.ScErrorCodeScecMissingValue),
		},
		{
			name:  "contract error in a version 4 meta",
			value: errorReturnMetaV4(t, hostErrorVal(101)),
			want:  xdr.ScErrorTypeSceContract,
			code:  101,
		},
		{
			name: "contract error in a version 4 meta's diagnostics",
			value: diagnosticMetaV4(t, pinChanges(t, testDiagnosticLedger),
				errorEvent(hostErrorVal(4))),
			want: xdr.ScErrorTypeSceContract,
			code: 4,
		},
		{
			name: "Soroban section on its own",
			value: xdr.SorobanTransactionMeta{
				ReturnValue: hostErrorVal(101),
			},
			want: xdr.ScErrorTypeSceContract,
			code: 101,
		},
		{
			name: "trap evidence",
			value: focus.TrapEvidence{
				Result: fixture(t, "tx_failed.res"),
				Meta:   trappedMeta,
			},
			want: xdr.ScErrorTypeSceContract,
			code: 4,
		},
		{
			name:  "RPC response",
			value: response,
			want:  xdr.ScErrorTypeSceContract,
			code:  4,
		},
		{
			name:  "pointer to an RPC response",
			value: &response,
			want:  xdr.ScErrorTypeSceContract,
			code:  4,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if !focus.AssertContractError(tb, tc.value, tc.want, tc.code) {
				t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
			}
			if tb.Failed() {
				t.Errorf("assertion reported a failure while returning true:\n%s", tb.Output())
			}
		})
	}
}

// TestAssertContractErrorFailureMessages pins what a failing assertion says.
//
// The message has to name both the error that was found and the one that was
// wanted, in the plain form the issue asks for, because that is the whole
// point of the assertion: a test that fails says which error it got.
func TestAssertContractErrorFailureMessages(t *testing.T) {
	t.Parallel()

	contractError := errorReturnMeta(t, hostErrorVal(101))
	trappedMeta := diagnosticMeta(t, pinChanges(t, testDiagnosticLedger),
		errorEvent(hostErrorVal(4)))

	noError := diagnosticMeta(t, pinChanges(t, testDiagnosticLedger), fnCall("transfer", false))

	tests := []struct {
		name     string
		call     func(focus.TB) bool
		contains []string
	}{
		{
			name: "wrong code",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, contractError,
					xdr.ScErrorTypeSceContract, 404)
			},
			contains: []string{
				"AssertContractError: got ScErrorTypeContract(101), want ScErrorTypeContract(404)",
			},
		},
		{
			name: "wrong category",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, contractError,
					xdr.ScErrorTypeSceStorage, uint32(xdr.ScErrorCodeScecMissingValue))
			},
			contains: []string{
				"got ScErrorTypeContract(101), want ScErrorTypeStorage(MissingValue)",
			},
		},
		{
			name: "wrong code in the diagnostics",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, trappedMeta,
					xdr.ScErrorTypeSceContract, 99)
			},
			contains: []string{
				"got ScErrorTypeContract(4), want ScErrorTypeContract(99)",
			},
		},
		{
			name: "no error recorded",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, noError,
					xdr.ScErrorTypeSceContract, 4)
			},
			contains: []string{
				"the invocation recorded no error",
				"ScErrorTypeContract(4)",
			},
		},
		{
			name: "a bare transaction result",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, fixture(t, "tx_failed.res"),
					xdr.ScErrorTypeSceContract, 4)
			},
			contains: []string{
				"a transaction result records that an operation failed but not which error it was",
				"transaction meta",
			},
		},
		{
			name: "a value that cannot be read",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, 42,
					xdr.ScErrorTypeSceContract, 4)
			},
			contains: []string{
				"meta value could not be read",
				"unsupported type int",
			},
		},
		{
			name: "a nil value",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, nil,
					xdr.ScErrorTypeSceContract, 4)
			},
			contains: []string{"value is nil"},
		},
		{
			name: "a response without diagnostics",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, rpcproto.GetTransactionResponse{},
					xdr.ScErrorTypeSceContract, 4)
			},
			contains: []string{
				"carries no diagnostic events",
				"diagnosticEventsXdr",
			},
		},
		{
			name: "a nil evidence pointer",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, (*focus.TrapEvidence)(nil),
					xdr.ScErrorTypeSceContract, 4)
			},
			contains: []string{"nil *TrapEvidence"},
		},
		{
			name: "evidence without a meta",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, focus.TrapEvidence{},
					xdr.ScErrorTypeSceContract, 4)
			},
			contains: []string{"the trap evidence carries no meta"},
		},
		{
			name: "an error outside the protocol's categories",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, contractError,
					xdr.ScErrorType(42), 4)
			},
			contains: []string{
				"got ScErrorTypeContract(101), want ScErrorType(42)(4)",
			},
		},
		{
			name: "a code the protocol does not define",
			call: func(tb focus.TB) bool {
				return focus.AssertContractError(tb, contractError,
					xdr.ScErrorTypeSceStorage, 999)
			},
			contains: []string{
				"got ScErrorTypeContract(101), want ScErrorTypeStorage(999)",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if tc.call(tb) {
				t.Fatal("assertion passed, want a failure")
			}
			msg, err := tb.Message()
			if err != nil {
				t.Fatalf("reading the failure message: %v", err)
			}
			for _, want := range tc.contains {
				if !strings.Contains(msg, want) {
					t.Errorf("failure message does not contain %q:\n%s", want, msg)
				}
			}
			if tb.Helpers == 0 {
				t.Error("assertion did not mark itself as a helper, so file:line points into the library")
			}
		})
	}
}

// TestAssertDiagnosticEventEmittedPasses covers the events that only exist in
// the diagnostic stream: a frame the host opened, a line the contract logged,
// and a contract event carried by a call that failed.
func TestAssertDiagnosticEventEmittedPasses(t *testing.T) {
	t.Parallel()

	contractID := testContractAddress

	tests := []struct {
		name string
		meta string
		want focus.Event
	}{
		{
			name: "fn call frame",
			meta: diagnosticMeta(t, pinChanges(t, testDiagnosticLedger),
				fnCall("transfer", true)),
			want: focus.Event{
				ContractID: contractID,
				Topics:     []any{focus.DiagnosticFnCall, nil, "transfer"},
			},
		},
		{
			name: "logged line",
			meta: diagnosticMeta(t, pinChanges(t, testDiagnosticLedger),
				logEvent("minted 10", true)),
			want: focus.Event{
				ContractID: contractID,
				Topics:     []any{"log"},
				Data:       diagString("minted 10"),
			},
		},
		{
			name: "contract event from a failed call",
			meta: diagnosticMeta(t, pinChanges(t, testDiagnosticLedger),
				contractEventInDiag(false)),
			want: focus.Event{
				ContractID: contractID,
				Topics:     []any{"transfer"},
				Data:       diagU32(7),
			},
		},
		{
			name: "version 4 diagnostic stream",
			meta: diagnosticMetaV4(t, pinChanges(t, testDiagnosticLedger),
				fnCall("transfer", true)),
			want: focus.Event{
				Topics: []any{focus.DiagnosticFnCall, nil, "transfer"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if !focus.AssertDiagnosticEventEmitted(tb, tc.meta, tc.want) {
				t.Errorf("diagnostic event was not matched:\n%s", tb.Output())
			}
			if tb.Failed() {
				t.Errorf("assertion reported a failure while returning true:\n%s", tb.Output())
			}
		})
	}
}

// TestAssertDiagnosticEventEmittedFailureMessage checks that a miss names the
// wanted event and lists the diagnostics that were there instead.
func TestAssertDiagnosticEventEmittedFailureMessage(t *testing.T) {
	t.Parallel()

	meta := diagnosticMeta(t, pinChanges(t, testDiagnosticLedger),
		fnCall("transfer", false),
		logEvent("transferring 10", false),
	)

	tb := focustest.New()
	if focus.AssertDiagnosticEventEmitted(tb, meta, focus.Event{
		Topics: []any{"fn_call", nil, "withdraw"},
	}) {
		t.Fatal("assertion matched an event that was not emitted")
	}

	msg, err := tb.Message()
	if err != nil {
		t.Fatalf("reading the failure message: %v", err)
	}
	for _, want := range []string{
		"AssertDiagnosticEventEmitted",
		"no diagnostic event matched",
		"events present (2)",
		"fn_call",
		"transferring 10",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("failure message does not contain %q:\n%s", want, msg)
		}
	}
}

// TestDiagnosticEventsReturnsMatcherEvents pins the escape hatch's shape: the
// events can be read back as focus.Event values and carry the stream position
// as well as the payload.
func TestDiagnosticEventsReturnsMatcherEvents(t *testing.T) {
	t.Parallel()

	meta := diagnosticMeta(t, pinChanges(t, testDiagnosticLedger),
		fnCall("transfer", true),
		contractEventInDiag(false),
	)

	tb := focustest.New()
	events := focus.DiagnosticEvents(tb, meta)
	if len(events) != 2 {
		t.Fatalf("DiagnosticEvents returned %d events, want 2:\n%s", len(events), tb.Output())
	}

	first := events[0]
	if first.Kind != focus.DiagnosticFnCall || first.Depth != 0 || first.Index != 0 {
		t.Errorf("first event = kind %q depth %d index %d, want fn_call at depth 0 index 0",
			first.Kind, first.Depth, first.Index)
	}
	if first.ContractID != testContractAddress {
		t.Errorf("first event contract = %q, want %q", first.ContractID, testContractAddress)
	}

	second := events[1]
	if second.InSuccessfulContractCall {
		t.Error("an event from a failed call is marked successful")
	}
	if data, ok := second.Data.(xdr.ScVal); !ok || data.Type != xdr.ScValTypeScvU32 {
		t.Errorf("second event payload = %v, want u32(7)", second.Data)
	}
}

// TestDiagnosticEventEmittedRequiresFatalf covers the require mirror.
func TestDiagnosticEventEmittedRequiresFatalf(t *testing.T) {
	t.Parallel()

	meta := diagnosticMeta(t, pinChanges(t, testDiagnosticLedger), fnCall("transfer", true))

	tb := focustest.New()
	require.DiagnosticEventEmitted(tb, meta, focus.Event{Topics: []any{"withdraw"}})
	if len(tb.Fatals) != 1 || len(tb.Errors) != 0 {
		t.Fatalf("require reported through Errorf; want one Fatalf (errors=%d fatals=%d)",
			len(tb.Errors), len(tb.Fatals))
	}
}

// TestContractErrorRequiresFatalf is the documented difference between the
// two packages: require stops the test, and its message is unchanged.
func TestContractErrorRequiresFatalf(t *testing.T) {
	t.Parallel()

	meta := errorReturnMeta(t, hostErrorVal(101))

	tb := focustest.New()
	require.ContractError(tb, meta, xdr.ScErrorTypeSceContract, 404)
	if len(tb.Fatals) != 1 || len(tb.Errors) != 0 {
		t.Fatalf("require reported through Errorf; want one Fatalf (errors=%d fatals=%d)",
			len(tb.Errors), len(tb.Fatals))
	}

	msg, err := tb.Message()
	if err != nil {
		t.Fatalf("reading the failure message: %v", err)
	}
	if !strings.Contains(msg, "got ScErrorTypeContract(101), want ScErrorTypeContract(404)") {
		t.Errorf("require lost the error comparison:\n%s", msg)
	}
}

// TestAssertContractDataDurabilityPasses covers the ways a transaction can
// write contract data: a created entry, an updated one, a restored one, and a
// version 4 meta. Temporary and persistent are asserted independently, since
// telling them apart is the whole point of the assertion.
func TestAssertContractDataDurabilityPasses(t *testing.T) {
	t.Parallel()

	contractID := constructorContractID(t, 0x10)
	counter := scSymbol("counter")
	cache := scSymbol("cache")

	meta := metaV3WithTx(t, []xdr.LedgerEntryChange{
		createdChange(contractDataEntry(t, contractID, counter, scU32(1), xdr.ContractDataDurabilityPersistent)),
		createdChange(contractDataEntry(t, contractID, cache, scU32(2), xdr.ContractDataDurabilityTemporary)),
	})

	updated := metaV3WithTx(t, []xdr.LedgerEntryChange{
		stateChange(contractDataEntry(t, contractID, counter, scU32(1), xdr.ContractDataDurabilityPersistent)),
		updatedChange(contractDataEntry(t, contractID, counter, scU32(2), xdr.ContractDataDurabilityPersistent)),
	})

	restored := metaV3WithTx(t, []xdr.LedgerEntryChange{
		restoredChange(contractDataEntry(t, contractID, counter, scU32(3), xdr.ContractDataDurabilityTemporary)),
	})

	v4 := mustMarshal(t, xdr.TransactionMeta{
		V: 4,
		V4: &xdr.TransactionMetaV4{
			TxChangesAfter: []xdr.LedgerEntryChange{
				createdChange(contractDataEntry(t, contractID, cache, scU32(4), xdr.ContractDataDurabilityPersistent)),
			},
		},
	})

	tests := []struct {
		name string
		meta focus.Value
		key  xdr.ScVal
		want xdr.ContractDataDurability
		opts []focus.Option
	}{
		{
			name: "persistent storage",
			meta: meta,
			key:  counter,
			want: xdr.ContractDataDurabilityPersistent,
		},
		{
			name: "temporary storage",
			meta: meta,
			key:  cache,
			want: xdr.ContractDataDurabilityTemporary,
		},
		{
			name: "an updated entry",
			meta: updated,
			key:  counter,
			want: xdr.ContractDataDurabilityPersistent,
		},
		{
			name: "a restored entry",
			meta: restored,
			key:  counter,
			want: xdr.ContractDataDurabilityTemporary,
		},
		{
			name: "a version 4 meta",
			meta: v4,
			key:  cache,
			want: xdr.ContractDataDurabilityPersistent,
		},
		{
			name: "with a label",
			meta: meta,
			key:  counter,
			want: xdr.ContractDataDurabilityPersistent,
			opts: []focus.Option{focus.WithLabel("step 2: allocate")},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if !focus.AssertContractDataDurability(tb, tc.meta, contractID, tc.key, tc.want, tc.opts...) {
				t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
			}
			if tb.Failed() {
				t.Errorf("assertion reported a failure while returning true:\n%s", tb.Output())
			}
		})
	}
}

// TestAssertContractDataDurabilityFailures pins what a deviating durability
// says: the key, the contract, the durability that was found and the one that
// was wanted. A key the transaction never wrote is a separate failure that
// lists the contract data that is there.
func TestAssertContractDataDurabilityFailures(t *testing.T) {
	t.Parallel()

	contractID := constructorContractID(t, 0x11)
	counter := scSymbol("counter")
	cache := scSymbol("cache")

	meta := metaV3WithTx(t, []xdr.LedgerEntryChange{
		createdChange(contractDataEntry(t, contractID, counter, scU32(1), xdr.ContractDataDurabilityPersistent)),
		createdChange(contractDataEntry(t, contractID, cache, scU32(2), xdr.ContractDataDurabilityTemporary)),
	})

	tests := []struct {
		name     string
		call     func(focus.TB) bool
		contains []string
	}{
		{
			name: "persistent where temporary was expected",
			call: func(tb focus.TB) bool {
				return focus.AssertContractDataDurability(tb, meta, contractID, counter,
					xdr.ContractDataDurabilityTemporary)
			},
			contains: []string{
				"AssertContractDataDurability",
				`contract data "counter"`,
				"has persistent durability, want temporary",
				"contract data present (2)",
				`"cache"`,
			},
		},
		{
			name: "temporary where persistent was expected",
			call: func(tb focus.TB) bool {
				return focus.AssertContractDataDurability(tb, meta, contractID, cache,
					xdr.ContractDataDurabilityPersistent)
			},
			contains: []string{
				`contract data "cache"`,
				"has temporary durability, want persistent",
			},
		},
		{
			name: "a key the transaction never wrote",
			call: func(tb focus.TB) bool {
				return focus.AssertContractDataDurability(tb, meta, contractID, scSymbol("missing"),
					xdr.ContractDataDurabilityPersistent)
			},
			contains: []string{
				`wrote no contract data for key "missing"`,
				"contract data present (2)",
			},
		},
		{
			name: "an empty contract id",
			call: func(tb focus.TB) bool {
				return focus.AssertContractDataDurability(tb, meta, "", counter,
					xdr.ContractDataDurabilityPersistent)
			},
			contains: []string{"contractID is empty"},
		},
		{
			name: "a contract id that is not a strkey",
			call: func(tb focus.TB) bool {
				return focus.AssertContractDataDurability(tb, meta, "CAAAA", counter,
					xdr.ContractDataDurabilityPersistent)
			},
			contains: []string{"not a valid strkey contract address"},
		},
		{
			name: "a meta with no contract data",
			call: func(tb focus.TB) bool {
				return focus.AssertContractDataDurability(tb, metaV2(t), contractID, counter,
					xdr.ContractDataDurabilityPersistent)
			},
			contains: []string{"carries no contract data changes"},
		},
		{
			name: "the label is shown",
			call: func(tb focus.TB) bool {
				return focus.AssertContractDataDurability(tb, meta, contractID, counter,
					xdr.ContractDataDurabilityTemporary, focus.WithLabel("step 2: allocate"))
			},
			contains: []string{"AssertContractDataDurability [step 2: allocate]"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if tc.call(tb) {
				t.Fatal("assertion passed, want a failure")
			}
			msg, err := tb.Message()
			if err != nil {
				t.Fatalf("reading the failure message: %v", err)
			}
			for _, want := range tc.contains {
				if !strings.Contains(msg, want) {
					t.Errorf("failure message does not contain %q:\n%s", want, msg)
				}
			}
		})
	}
}

// TestContractDataDurabilityRequiresFatalf covers the require mirror.
func TestContractDataDurabilityRequiresFatalf(t *testing.T) {
	t.Parallel()

	contractID := constructorContractID(t, 0x12)
	counter := scSymbol("counter")
	meta := metaV3WithTx(t, []xdr.LedgerEntryChange{
		createdChange(contractDataEntry(t, contractID, counter, scU32(1), xdr.ContractDataDurabilityPersistent)),
	})

	tb := focustest.New()
	require.ContractDataDurability(tb, meta, contractID, counter, xdr.ContractDataDurabilityTemporary)
	if len(tb.Fatals) != 1 || len(tb.Errors) != 0 {
		t.Fatalf("require reported through Errorf; want one Fatalf (errors=%d fatals=%d)",
			len(tb.Errors), len(tb.Fatals))
	}

	msg, err := tb.Message()
	if err != nil {
		t.Fatalf("reading the failure message: %v", err)
	}
	if !strings.Contains(msg, "has persistent durability, want temporary") {
		t.Errorf("require lost the durability comparison:\n%s", msg)
	}
}

// buildV4Meta wraps per-operation events in the version 4 meta protocol 23
// produces, one OperationMetaV2 per argument.
func buildV4Meta(tb testing.TB, ops ...[]xdr.ContractEvent) string {
	tb.Helper()
	meta := xdr.TransactionMetaV4{}
	for _, events := range ops {
		meta.Operations = append(meta.Operations, xdr.OperationMetaV2{Events: events})
	}
	return mustMarshal(tb, xdr.TransactionMeta{V: 4, V4: &meta})
}

// depositRefundMeta is a three-operation transaction: operation 0 deposits,
// operation 1 emits nothing and operation 2 refunds.
func depositRefundMeta(t *testing.T) string {
	t.Helper()
	return buildV4Meta(t,
		[]xdr.ContractEvent{contractEvent(t, "deposit", 1)},
		nil,
		[]xdr.ContractEvent{contractEvent(t, "refund", 2)},
	)
}

func TestOperationEventAssertions(t *testing.T) {
	t.Parallel()

	v4 := depositRefundMeta(t)
	v3 := buildSorobanMeta(t, contractEvent(t, "refund", 2))
	refund := focus.Event{Topics: []any{"refund"}}

	t.Run("an event matches the operation that emitted it", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if !focus.AssertOperationEventEmitted(tb, v4, 2, refund) {
			t.Fatalf("refund not found in operation 2: %s", tb.Output())
		}
		if !focus.AssertOperationEventCount(tb, v4, 1, 0) || !focus.AssertOperationEventCount(tb, v4, 0, 1) {
			t.Fatalf("operation counts are wrong: %s", tb.Output())
		}
		// Without an operation, a V4 meta is searched across every operation.
		if !focus.AssertEventEmitted(tb, v4, refund) || !focus.AssertEventCount(tb, v4, 2) {
			t.Fatalf("V4 events are not read: %s", tb.Output())
		}
	})

	t.Run("the wrong operation fails and names positions", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertOperationEventEmitted(tb, v4, 0, refund) {
			t.Fatal("the refund matched the deposit operation")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"AssertOperationEventEmitted: no event matched", "op[0] event[0]", "op[2] event[0]"} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})

	t.Run("a wrong count names the operation", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertOperationEventCount(tb, v4, 0, 2) {
			t.Fatal("the count passed")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "operation 0 emitted 1 event(s), want 2") {
			t.Errorf("message does not give the operation's count:\n%s", msg)
		}
	})

	for _, tc := range []struct {
		name string
		meta string
		op   int
		want string
	}{
		{"past the last V4 operation", v4, 3, "operation 3 is out of range: the meta records 3 operation(s)"},
		{"a negative index", v4, -1, "operation -1 is out of range"},
		{"a V3 meta has only operation 0", v3, 1, "operation 1 is out of range: the meta records 1 operation(s)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for name, check := range map[string]func(*focustest.TB) bool{
				"emitted": func(tb *focustest.TB) bool { return focus.AssertOperationEventEmitted(tb, tc.meta, tc.op, refund) },
				"count":   func(tb *focustest.TB) bool { return focus.AssertOperationEventCount(tb, tc.meta, tc.op, 0) },
			} {
				tb := focustest.New()
				if check(tb) {
					t.Fatalf("%s: out-of-range operation passed", name)
				}
				if msg, _ := tb.Message(); !strings.Contains(msg, tc.want) {
					t.Errorf("%s: message does not contain %q:\n%s", name, tc.want, msg)
				}
			}
		})
	}

	t.Run("V3 events belong to operation 0", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if !focus.AssertOperationEventEmitted(tb, v3, 0, refund) {
			t.Fatalf("V3 event not in operation 0: %s", tb.Output())
		}
		events := focus.Events(tb, v3)
		if len(events) != 1 || events[0].OperationIndex == nil || *events[0].OperationIndex != 0 {
			t.Fatalf("Events(V3) = %+v, want one event of operation 0", events)
		}
	})

	t.Run("Events reports each V4 event's operation", func(t *testing.T) {
		t.Parallel()
		events := focus.Events(focustest.New(), v4)
		if len(events) != 2 || *events[0].OperationIndex != 0 || *events[1].OperationIndex != 2 {
			t.Fatalf("Events(V4) operations are wrong: %+v", events)
		}
	})
}

func TestAssertEventsEqualNamesOperationPositions(t *testing.T) {
	t.Parallel()

	v4 := depositRefundMeta(t)
	op0, op2 := 0, 2

	tb := focustest.New()
	if !focus.AssertEventsEqual(tb, v4, []focus.Event{
		{Topics: []any{"deposit"}, OperationIndex: &op0},
		{Topics: []any{"refund"}, OperationIndex: &op2},
	}) {
		t.Fatalf("matching per-operation events failed: %s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertEventsEqual(tb, v4, []focus.Event{
		{Topics: []any{"deposit"}},
		{Topics: []any{"withdraw"}},
	}) {
		t.Fatal("a wrong topic passed")
	}
	msg, _ := tb.Message()
	for _, want := range []string{"op[2] event[0]: event 1 of 2 does not match", "  op[0] event[0] ", "  op[2] event[0] "} {
		if !strings.Contains(msg, want) {
			t.Errorf("message does not contain %q:\n%s", want, msg)
		}
	}

	tb = focustest.New()
	if focus.AssertEventsEqual(tb, v4, []focus.Event{
		{Topics: []any{"deposit"}},
		{Topics: []any{"refund"}, OperationIndex: &op0},
	}) {
		t.Fatal("an event from the wrong operation passed")
	}
	msg, _ = tb.Message()
	if !strings.Contains(msg, "operation: emitted by operation 2, want operation 0") {
		t.Errorf("message does not name the operation mismatch:\n%s", msg)
	}
}

func TestAssertEventsContainInOrder(t *testing.T) {
	t.Parallel()

	// approve, transfer and burn, with unrelated events interleaved.
	meta := buildSorobanMeta(t,
		eventWithTopics(t, 1, "mint"),
		eventWithTopics(t, 2, "approve"),
		eventWithTopics(t, 3, "log"),
		eventWithTopics(t, 4, "transfer"),
		eventWithTopics(t, 5, "transfer"),
		eventWithTopics(t, 6, "burn"),
		eventWithTopics(t, 7, "log"),
	)
	wanted := func(topics ...string) []focus.Event {
		out := make([]focus.Event, 0, len(topics))
		for _, tpc := range topics {
			out = append(out, focus.Event{Topics: []any{tpc}})
		}
		return out
	}

	passing := map[string][]focus.Event{
		"interleaved events are skipped": wanted("approve", "transfer", "burn"),
		"a repeated event matches twice": wanted("transfer", "transfer"),
		"the empty list":                 nil,
		"payloads are matched":           {{Topics: []any{"transfer"}, Data: scU32(5)}, {Topics: []any{"burn"}}},
	}
	for name, want := range passing {
		tb := focustest.New()
		if !focus.AssertEventsContainInOrder(tb, meta, want) {
			t.Errorf("%s: failed:\n%s", name, tb.Output())
		}
	}
	tb := focustest.New()
	if !focus.AssertEventsContainInOrder(tb, meta,
		[]focus.Event{{Topics: []any{"approve"}, Data: scU32(99)}, {Topics: []any{"burn"}}},
		focus.IgnoreEventData()) {
		t.Errorf("IgnoreEventData did not apply:\n%s", tb.Output())
	}

	failing := []struct {
		name string
		want []focus.Event
		out  []string
	}{
		{"wrong order", wanted("burn", "approve"), []string{
			"matched 1 of 2 wanted event(s) in order; next wanted (#2): topics[\"approve\"]",
			"wanted #1 matched event [5]",
			"wanted #2 was emitted at event [1], before the event wanted #1 matched; the events are out of order",
			"events after the last match (event [5]) (1):",
			"[6] ",
		}},
		{"missing event", wanted("approve", "refund"), []string{
			"matched 1 of 2", `next wanted (#2): topics["refund"]`,
			"events after the last match (event [1]) (5):", "[2] ", "[6] ",
		}},
		{"nothing matched", wanted("refund"), []string{
			"matched 0 of 1", "events searched (7):", "[0] ",
		}},
		{"nothing after the last match", wanted("log", "log", "log"), []string{
			"matched 2 of 3", "no events were emitted after the last match (event [6])",
		}},
	}
	for _, tc := range failing {
		tb := focustest.New()
		if focus.AssertEventsContainInOrder(tb, meta, tc.want) {
			t.Errorf("%s: passed", tc.name)
			continue
		}
		for _, w := range tc.out {
			if !strings.Contains(tb.Output(), w) {
				t.Errorf("%s: output lacks %q:\n%s", tc.name, w, tb.Output())
			}
		}
		if strings.Contains(tc.name, "missing") && strings.Contains(tb.Output(), "[0] ") {
			t.Errorf("%s: events before the last match were listed:\n%s", tc.name, tb.Output())
		}
	}

	tb = focustest.New()
	if focus.AssertEventsContainInOrder(tb, buildSorobanMeta(t), wanted("approve")) ||
		!strings.Contains(tb.Output(), "the transaction emitted no contract events") {
		t.Errorf("an empty meta was not described:\n%s", tb.Output())
	}

	tb = focustest.New()
	require.EventsContainInOrder(tb, meta, wanted("burn", "approve"))
	if tb.FatalCount() == 0 || tb.ErrorCount() != 0 {
		t.Errorf("the require mirror did not stop the test:\n%s", tb.Output())
	}
}
