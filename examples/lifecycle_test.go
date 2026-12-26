package examples_test

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// Values from the recorded testnet run that produced testdata/lifecycle.
// The throwaway account addresses are public keys, not secrets.
const (
	lifecycleFunder      = "GD42NOQN6PKAGERNLQEIDBZ4MZ4NI6WTCITOGCPCAN2G7VOGGHT4464L"
	lifecycleClaimant    = "GANOHRQ5DZJCJ2AFJMP42P6TLUUWORKOQXFZVF6GR7VCTTTCAWXGJIRY"
	lifecycleNativeSAC   = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"
	lifecycleFundStroops = int64(10_0000000) // 10 XLM
	lifecycleSettle      = uint64(1_0000000) // 1 XLM
)

// lifecycleFixture loads the checked-in fixture for one step of the recorded
// run. The hashes in out/hashes.txt are the same list passed to
// `focus capture tx --batch`.
func lifecycleFixture(t *testing.T, prefix, kind string) string {
	t.Helper()

	hash := lifecycleHash(t, prefix)
	short := hash
	if len(short) > 8 {
		short = short[:8]
	}
	name := fmt.Sprintf("%s_%s_%s.golden.json", prefix, short, kind)
	path := filepath.Join("testdata", "lifecycle", name)

	fixture, err := golden.Load(path)
	if err != nil {
		t.Fatalf("loading %s: %v", path, err)
	}
	return fixture.XDR
}

func lifecycleHash(t *testing.T, prefix string) string {
	t.Helper()

	path := filepath.Join("out", "hashes.txt")
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("opening %s: %v", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == prefix {
			return fields[1]
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	t.Fatalf("%s has no hash for prefix %q", path, prefix)
	return ""
}

// lifecycleBalanceID reads the balance id assigned by the recorded
// CreateClaimableBalance result.
func lifecycleBalanceID(t *testing.T, resultXDR string) xdr.ClaimableBalanceId {
	t.Helper()

	var result xdr.TransactionResult
	if err := xdr.SafeUnmarshalBase64(resultXDR, &result); err != nil {
		t.Fatalf("decoding create claimable balance result: %v", err)
	}
	results, ok := result.Result.GetResults()
	if !ok || len(results) == 0 {
		t.Fatalf("create claimable balance result carries no operation results")
	}
	tr, ok := results[0].GetTr()
	if !ok {
		t.Fatalf("create claimable balance operation result is not an inner result")
	}
	created, ok := tr.GetCreateClaimableBalanceResult()
	if !ok || created.BalanceId == nil {
		t.Fatalf("operation result carries no claimable balance id")
	}
	return *created.BalanceId
}

func lifecycleScAddress(t *testing.T, addr string) xdr.ScVal {
	t.Helper()

	raw, err := strkey.Decode(strkey.VersionByteAccountID, addr)
	if err != nil {
		t.Fatalf("decoding address %s: %v", addr, err)
	}
	var pub xdr.Uint256
	copy(pub[:], raw)
	return xdr.ScVal{
		Type: xdr.ScValTypeScvAddress,
		Address: &xdr.ScAddress{
			Type:      xdr.ScAddressTypeScAddressTypeAccount,
			AccountId: &xdr.AccountId{Type: xdr.PublicKeyTypePublicKeyTypeEd25519, Ed25519: &pub},
		},
	}
}

func lifecycleScString(s string) xdr.ScVal {
	value := xdr.ScString(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvString, Str: &value}
}

func lifecycleScI128(amount uint64) xdr.ScVal {
	return xdr.ScVal{
		Type: xdr.ScValTypeScvI128,
		I128: &xdr.Int128Parts{Hi: 0, Lo: xdr.Uint64(amount)},
	}
}

// TestLifecycleRecordedFixtures asserts on fixtures captured from one live
// testnet run of examples/lifecycle.ts. It makes no network calls, so it runs
// offline in CI.
//
// To record a new run, run the TypeScript example from examples/, then:
//
//	focus capture tx --batch out/hashes.txt --out testdata/lifecycle --force
//
// Update the recorded account addresses above if Friendbot generated new
// throwaway keypairs.
func TestLifecycleRecordedFixtures(t *testing.T) {
	t.Parallel()

	fundEnvelope := lifecycleFixture(t, "fund", "envelope")
	fundResult := lifecycleFixture(t, "fund", "result")
	fundMeta := lifecycleFixture(t, "fund", "meta")

	claimEnvelope := lifecycleFixture(t, "claim", "envelope")
	claimResult := lifecycleFixture(t, "claim", "result")
	claimMeta := lifecycleFixture(t, "claim", "meta")

	settleEnvelope := lifecycleFixture(t, "settle", "envelope")
	settleResult := lifecycleFixture(t, "settle", "result")
	settleMeta := lifecycleFixture(t, "settle", "meta")

	// Step 1: the fund transaction created the claimable balance for the
	// claimant and holds the expected amount.
	focus.AssertOperationTypes(t, fundEnvelope, "create_claimable_balance")
	focus.AssertOperationResultCode(t, fundResult, 0, "create_claimable_balance_success")
	focus.AssertClaimableBalanceCreated(t, fundMeta, lifecycleClaimant, lifecycleFundStroops)

	// Step 2: the claim transaction claimed the exact balance from step 1.
	balanceID := lifecycleBalanceID(t, fundResult)
	focus.AssertOperationTypes(t, claimEnvelope, "claim_claimable_balance")
	focus.AssertOperationResultCode(t, claimResult, 0, "claim_claimable_balance_success")
	focus.AssertClaimableBalanceRevoked(t, claimMeta, balanceID)

	// Step 4: the settle transaction called the native Stellar Asset Contract
	// transfer and emitted the contract event in Protocol 23 V4 operation meta.
	focus.AssertOperationTypes(t, settleEnvelope, "invoke_host_function")
	focus.AssertOperationResultCode(t, settleResult, 0, "invoke_host_function_success")
	focus.AssertEventEmitted(t, settleMeta, focus.Event{
		ContractID: lifecycleNativeSAC,
		Topics: []any{
			"transfer",
			lifecycleScAddress(t, lifecycleFunder),
			lifecycleScAddress(t, lifecycleClaimant),
			lifecycleScString("native"),
		},
		Data: lifecycleScI128(lifecycleSettle),
	})
}
