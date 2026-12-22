package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/faketb"
	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// captured is the path of a fixture recorded from testnet: "invoke" is a
// contract call that emits an event and returns a value, "payment" a credit
// payment, each with its envelope, result and meta.
func captured(name string) string {
	return filepath.Join("testdata", name+".golden.json")
}

func allSuggestions(t *testing.T, args ...string) string {
	t.Helper()
	stdout, stderr, err := runAssertForTest(t, "", append(args, "--all")...)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(stderr, "Left out") {
		t.Errorf("a suggestion did not hold for its own input:\n%s", stderr)
	}
	return stdout
}

// envelopeWithOps builds an envelope of the given operation bodies.
func envelopeWithOps(t *testing.T, bodies ...xdr.OperationBody) *xdr.TransactionEnvelope {
	t.Helper()
	env := &xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTx,
		V1:   &xdr.TransactionV1Envelope{Tx: xdr.Transaction{SourceAccount: testMuxed(t, txSource)}},
	}
	for _, body := range bodies {
		env.V1.Tx.Operations = append(env.V1.Tx.Operations, xdr.Operation{Body: body})
	}
	return env
}

func testAsset(t *testing.T) xdr.Asset {
	t.Helper()
	asset, err := xdr.NewCreditAsset("USDC", txDest)
	if err != nil {
		t.Fatal(err)
	}
	return asset
}

func TestAssertSorobanFixture(t *testing.T) {
	t.Parallel()

	stdout := allSuggestions(t, captured("invoke.envelope"),
		"--result", captured("invoke.result"), "--meta", captured("invoke.meta"))
	for _, want := range []string{
		`focus.AssertInvokeHostFunctionArgs(t, focus.Operation(t, tx, 0), "CB6IEH5JLANS2BYMOCHGZXJJ5YNI4TINI2MJUPZURM4GNA2F533U2C4U", "ping", []any{`,
		`focus.ScVal(t, "USDC_USD")`,
		`focus.AssertContractAuthValid(t, tx, "GBG3MRVW4NSJOIRMRMD36E55UKY45TWSPVMQBQ7UFQTJJ6J62HIZEBLV", focus.ContractCall{`,
		`focus.AssertSorobanResources(t, tx, 543811, 0, 344)`,
		`focus.AssertResourceFee(t, tx, 8723)`,
		`focus.AssertFootprintExact(t, tx, []string{"AAAAB`,
		`focus.AssertSucceeded(t, result)`,
		`focus.AssertOperationResultCode(t, result, 0, "invoke_host_function_success")`,
		`focus.AssertEventCount(t, meta, 1)`,
		`focus.AssertEventEmitted(t, meta, focus.Event{ContractID: "CB6I`,
		`focus.AssertReturnValue(t, meta, focus.ScVal(t, uint64(47486)))`,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output does not contain %s\n%s", want, stdout)
		}
	}
}

func TestAssertPaymentFixture(t *testing.T) {
	t.Parallel()

	stdout := allSuggestions(t, captured("payment.envelope"),
		"--result", captured("payment.result"), "--meta", captured("payment.meta"))
	const (
		dest  = "GD5ZLB2QW56QYP4NOJS4H3YET2AFAYMGCDZHH4OXVAOOYAELCNJRRIWS"
		asset = "XRF:GBQSZCKDHCAVPLMZLXCN4TF3XJNV33DGJQMSPEHCEEVETTLQZ6CU4K52"
	)
	for _, want := range []string{
		`focus.AssertPayment(t, tx, 0, "` + dest + `", 1000000000000000000, "` + asset + `")`,
		`focus.AssertOperationResultCode(t, result, 0, "payment_success")`,
		`focus.AssertBalanceChanged(t, meta, "` + dest + `", "` + asset + `", 1000000000000000000)`,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output does not contain %s\n%s", want, stdout)
		}
	}
}

func TestAssertFailedResult(t *testing.T) {
	t.Parallel()

	seeds := filepath.Join("..", "..", "pkg", "fuzz", "testdata")
	stdout := allSuggestions(t, filepath.Join(seeds, "tx_failed.env.txt"),
		"--result", filepath.Join(seeds, "tx_failed.res.txt"))
	if !strings.Contains(stdout, `focus.AssertResultCode(t, result, "tx_fee_bump_inner_failed")`) {
		t.Errorf("the failure is not asserted:\n%s", stdout)
	}
	if strings.Contains(stdout, "AssertSucceeded") {
		t.Errorf("a failed transaction is asserted to succeed:\n%s", stdout)
	}
}

// TestOperationCandidates covers each typed operation: what is suggested holds
// for the envelope it came from and fails on one with other operations.
func TestOperationCandidates(t *testing.T) {
	t.Parallel()

	asset := testAsset(t)
	dest := testMuxed(t, txDest).ToAccountId()
	poolLine := xdr.ChangeTrustAsset{Type: xdr.AssetTypeAssetTypePoolShare}

	env := envelopeWithOps(t,
		xdr.OperationBody{Type: xdr.OperationTypePayment, PaymentOp: &xdr.PaymentOp{
			Destination: testMuxed(t, txDest), Asset: asset, Amount: 7}},
		xdr.OperationBody{Type: xdr.OperationTypeCreateAccount, CreateAccountOp: &xdr.CreateAccountOp{
			Destination: dest, StartingBalance: 8}},
		xdr.OperationBody{Type: xdr.OperationTypeChangeTrust, ChangeTrustOp: &xdr.ChangeTrustOp{
			Line: asset.ToChangeTrustAsset(), Limit: 9}},
		xdr.OperationBody{Type: xdr.OperationTypeManageSellOffer, ManageSellOfferOp: &xdr.ManageSellOfferOp{
			Selling: asset, Buying: xdr.MustNewNativeAsset(), Amount: 1, Price: xdr.Price{N: 3, D: 2}}},
		xdr.OperationBody{Type: xdr.OperationTypeManageBuyOffer, ManageBuyOfferOp: &xdr.ManageBuyOfferOp{
			Selling: asset, Buying: xdr.MustNewNativeAsset(), BuyAmount: 1, Price: xdr.Price{N: 5, D: 4}}},
		xdr.OperationBody{Type: xdr.OperationTypeCreatePassiveSellOffer, CreatePassiveSellOfferOp: &xdr.CreatePassiveSellOfferOp{
			Selling: asset, Buying: xdr.MustNewNativeAsset(), Amount: 1, Price: xdr.Price{N: 7, D: 6}}},
		xdr.OperationBody{Type: xdr.OperationTypeChangeTrust, ChangeTrustOp: &xdr.ChangeTrustOp{Line: poolLine}},
		xdr.OperationBody{Type: xdr.OperationTypeInflation},
	)
	want := []string{
		`focus.AssertPayment(t, env, 0, "` + txDest + `", 7, "USDC:` + txDest + `")`,
		`focus.AssertCreateAccount(t, env, 1, "` + txDest + `", 8)`,
		`focus.AssertChangeTrust(t, env, 2, "USDC:` + txDest + `", 9)`,
		`focus.AssertOfferPriceRatio(t, focus.Operation(t, env, 3), 3, 2)`,
		`focus.AssertPassiveOffer(t, focus.Operation(t, env, 3), false)`,
		`focus.AssertOfferPriceRatio(t, focus.Operation(t, env, 4), 5, 4)`,
		`focus.AssertPassiveOffer(t, focus.Operation(t, env, 4), false)`,
		`focus.AssertOfferPriceRatio(t, focus.Operation(t, env, 5), 7, 6)`,
		`focus.AssertPassiveOffer(t, focus.Operation(t, env, 5), true)`,
	}

	candidates := operationCandidates(env, "env")
	if len(candidates) != len(want) {
		t.Fatalf("got %d suggestions, want %d: %+v", len(candidates), len(want), candidates)
	}
	// Passing the value rather than its XDR lets the pool operation stay a
	// stub: it has no suggestion, so nothing reads it.
	env.V1.Tx.Operations = env.V1.Tx.Operations[:6]
	encoded := mustEncodeTx(t, *env)
	other := buildTx(t, testTx{ops: 1})
	for i, c := range candidates {
		if c.snippet != want[i] {
			t.Errorf("snippet %d = %s\nwant %s", i, c.snippet, want[i])
		}
		tb := faketb.New()
		if !c.check(tb, encoded) {
			t.Errorf("%s does not hold for its own transaction:\n%s", c.title, tb.Output())
		}
		if c.check(tb, other) {
			t.Errorf("%s passes for a different transaction", c.title)
		}
	}
}

// TestAddressCredentialsCandidate covers an authorization signed by an address
// other than the source, and one that creates a contract.
func TestAddressCredentialsCandidate(t *testing.T) {
	t.Parallel()

	signer := testMuxed(t, txDest).ToAccountId()
	address := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &signer}
	create := xdr.CreateContractArgs{
		ContractIdPreimage: xdr.ContractIdPreimage{
			Type:        xdr.ContractIdPreimageTypeContractIdPreimageFromAddress,
			FromAddress: &xdr.ContractIdPreimageFromAddress{Address: address},
		},
		Executable: xdr.ContractExecutable{Type: xdr.ContractExecutableTypeContractExecutableStellarAsset},
	}
	env := envelopeWithOps(t, xdr.OperationBody{
		Type: xdr.OperationTypeInvokeHostFunction,
		InvokeHostFunctionOp: &xdr.InvokeHostFunctionOp{
			HostFunction: xdr.HostFunction{
				Type: xdr.HostFunctionTypeHostFunctionTypeCreateContract, CreateContract: &create,
			},
			Auth: []xdr.SorobanAuthorizationEntry{{
				Credentials: xdr.SorobanCredentials{
					Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
					Address: &xdr.SorobanAddressCredentials{
						Address: address, Signature: xdr.ScVal{Type: xdr.ScValTypeScvVoid},
					},
				},
				RootInvocation: xdr.SorobanAuthorizedInvocation{
					Function: xdr.SorobanAuthorizedFunction{
						Type:                 xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeCreateContractHostFn,
						CreateContractHostFn: &create,
					},
				},
			}},
		},
	})

	candidates := operationCandidates(env, "tx")
	if len(candidates) != 1 {
		t.Fatalf("got %d suggestions, want the authorization alone: %+v", len(candidates), candidates)
	}
	if want := `focus.AssertContractAuthValid(t, tx, "` + txDest + `", focus.ContractCall{})`; candidates[0].snippet != want {
		t.Errorf("snippet = %s\nwant %s", candidates[0].snippet, want)
	}
	tb := faketb.New()
	if !candidates[0].check(tb, mustEncodeTx(t, *env)) {
		t.Errorf("the suggestion does not hold:\n%s", tb.Output())
	}
}

// TestScValExprReadsBack checks the two spellings agree: a value is written in
// its short form only where that form means the same value.
func TestScValExprReadsBack(t *testing.T) {
	t.Parallel()

	tb := faketb.New()
	encoded, err := xdr.MarshalBase64(xdr.ScVal{Type: xdr.ScValTypeScvVoid})
	if err != nil {
		t.Fatal(err)
	}
	str, err := xdr.NewScVal(xdr.ScValTypeScvString, xdr.ScString("hi"))
	if err != nil {
		t.Fatal(err)
	}
	strEncoded, err := xdr.MarshalBase64(str)
	if err != nil {
		t.Fatal(err)
	}
	// A symbol spelled like an address would be read back as one.
	lookalike, err := xdr.NewScVal(xdr.ScValTypeScvSymbol, xdr.ScSymbol(txSource))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		value xdr.ScVal
		want  string
	}{
		{focus.ScVal(tb, "transfer"), `focus.ScVal(t, "transfer")`},
		{focus.ScVal(tb, txSource), `focus.ScVal(t, "` + txSource + `")`},
		{focus.ScVal(tb, true), `focus.ScVal(t, true)`},
		{focus.ScVal(tb, uint32(1)), `focus.ScVal(t, uint32(1))`},
		{focus.ScVal(tb, int32(-1)), `focus.ScVal(t, int32(-1))`},
		{focus.ScVal(tb, uint64(1)), `focus.ScVal(t, uint64(1))`},
		{focus.ScVal(tb, int64(-1)), `focus.ScVal(t, int64(-1))`},
		{xdr.ScVal{Type: xdr.ScValTypeScvVoid}, `focus.ScVal(t, "` + encoded + `")`},
		{str, `focus.ScVal(t, "` + strEncoded + `")`},
	} {
		if got := scValExpr(tc.value); got != tc.want {
			t.Errorf("scValExpr(%s) = %s, want %s", tc.value.String(), got, tc.want)
		}
	}
	if got := scValExpr(lookalike); strings.Contains(got, txSource) {
		t.Errorf("a symbol that reads back as an address was written as one: %s", got)
	}
	if tb.Failed() {
		t.Errorf("building the values failed:\n%s", tb.Output())
	}
}

func TestHoldingDropsWhatFails(t *testing.T) {
	t.Parallel()

	tx := originalTx(t)
	kept, dropped := holding([]candidate{
		{title: "right", check: func(t focus.TB, v focus.Value) bool { return focus.AssertFee(t, v, 1200) }},
		{title: "wrong", check: func(t focus.TB, v focus.Value) bool { return focus.AssertFee(t, v, 1) }},
	}, map[input]focus.Value{inputTransaction: tx})
	if len(kept) != 1 || kept[0].title != "right" || len(dropped) != 1 || dropped[0] != "wrong" {
		t.Errorf("kept %+v, dropped %v", kept, dropped)
	}
}

func TestAssertInputErrors(t *testing.T) {
	t.Parallel()

	tx := originalTx(t)
	garbled := filepath.Join(t.TempDir(), "garbled.golden.json")
	if err := os.WriteFile(garbled, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	twoOps := buildTx(t, testTx{ops: 2})

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"missing fixture":       {[]string{"no/such.golden.json"}, "reading the transaction: reading a TransactionEnvelope fixture"},
		"directory":             {[]string{"testdata"}, "is a directory"},
		"unreadable fixture":    {[]string{garbled}, "parsing"},
		"fixture of other type": {[]string{captured("payment.meta")}, "holds a TransactionMeta, want a TransactionEnvelope"},
		"bad result":            {[]string{tx, "--result", "AAAA"}, "reading the result"},
		"bad meta":              {[]string{tx, "--meta", "AAAA"}, "reading the meta"},
		"another's result":      {[]string{twoOps, "--result", captured("payment.result")}, "not the same transaction"},
		"result name taken":     {[]string{tx, "--result", "x", "--var", "result"}, "choose another"},
		"meta name taken":       {[]string{tx, "--meta", "x", "--var", "meta"}, "choose another"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			stdout, _, err := runAssertForTest(t, "", append(tc.args, "--all")...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
			if stdout != "" {
				t.Errorf("a failed command printed:\n%s", stdout)
			}
		})
	}
}

// TestAssertBase64AndFixtureAgree checks a path is only another way to give
// the same input.
func TestAssertBase64AndFixtureAgree(t *testing.T) {
	t.Parallel()

	fixture, err := golden.Load(captured("payment.envelope"))
	if err != nil {
		t.Fatal(err)
	}
	if a, b := allSuggestions(t, fixture.XDR), allSuggestions(t, captured("payment.envelope")); a != b {
		t.Errorf("base64 gave\n%s\nthe fixture gave\n%s", a, b)
	}
}
