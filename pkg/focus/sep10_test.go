package focus_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

const sep10Passphrase = "sep-10 test network passphrase"

// sep10TestAccount is an Ed25519 keypair a SEP-10 test controls, standing
// in for either the server or the client.
type sep10TestAccount struct {
	address string
	public  ed25519.PublicKey
	private ed25519.PrivateKey
}

func newSEP10TestAccount(t *testing.T) sep10TestAccount {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	return sep10TestAccount{
		address: strkey.MustEncode(strkey.VersionByteAccountID, pub),
		public:  pub,
		private: priv,
	}
}

// sep10ChallengeOptions configures sep10Challenge, with defaults that build
// a minimal, otherwise-correct challenge.
type sep10ChallengeOptions struct {
	homeDomain       string
	webAuthDomain    string // when set, adds the operation
	nonceLen         int
	minTime, maxTime int64
	memo             *xdr.Memo
	skipServerSig    bool
	skipClientSig    bool
	tamperSeqNum     bool
	omitFirstOp      bool
}

// sep10Challenge builds a transaction envelope shaped like the one a
// SEP-10 auth service issues, signed as configured.
func sep10Challenge(t *testing.T, server, client sep10TestAccount, opts sep10ChallengeOptions) xdr.TransactionEnvelope {
	t.Helper()

	if opts.homeDomain == "" {
		opts.homeDomain = "example.com"
	}
	if opts.nonceLen == 0 {
		opts.nonceLen = 48
	}
	if opts.maxTime == 0 {
		opts.minTime, opts.maxTime = 1_700_000_000, 1_700_000_300
	}

	nonce := make(xdr.DataValue, opts.nonceLen)
	for i := range nonce {
		nonce[i] = byte(i)
	}

	var ops []xdr.Operation
	if !opts.omitFirstOp {
		clientSrc := mustMuxed(t, client.address)
		ops = append(ops, xdr.Operation{
			SourceAccount: &clientSrc,
			Body: xdr.OperationBody{
				Type: xdr.OperationTypeManageData,
				ManageDataOp: &xdr.ManageDataOp{
					DataName:  xdr.String64(opts.homeDomain + " auth"),
					DataValue: &nonce,
				},
			},
		})
	}
	if opts.webAuthDomain != "" {
		value := xdr.DataValue(opts.webAuthDomain)
		ops = append(ops, xdr.Operation{
			Body: xdr.OperationBody{
				Type: xdr.OperationTypeManageData,
				ManageDataOp: &xdr.ManageDataOp{
					DataName:  "web_auth_domain",
					DataValue: &value,
				},
			},
		})
	}

	seq := int64(0)
	if opts.tamperSeqNum {
		seq = 7
	}

	memo := xdr.Memo{Type: xdr.MemoTypeMemoNone}
	if opts.memo != nil {
		memo = *opts.memo
	}

	tx := xdr.Transaction{
		SourceAccount: mustMuxed(t, server.address),
		Fee:           100 * xdr.Uint32(len(ops)),
		SeqNum:        xdr.SequenceNumber(seq),
		Cond: xdr.Preconditions{
			Type: xdr.PreconditionTypePrecondTime,
			TimeBounds: &xdr.TimeBounds{
				MinTime: xdr.TimePoint(opts.minTime),
				MaxTime: xdr.TimePoint(opts.maxTime),
			},
		},
		Memo:       memo,
		Operations: ops,
	}

	env := xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTx,
		V1:   &xdr.TransactionV1Envelope{Tx: tx},
	}

	hash, err := network.HashTransactionInEnvelope(env, sep10Passphrase)
	if err != nil {
		t.Fatalf("HashTransactionInEnvelope() error = %v", err)
	}
	if !opts.skipServerSig {
		env.V1.Signatures = append(env.V1.Signatures, sep10Sign(server, hash))
	}
	if !opts.skipClientSig {
		env.V1.Signatures = append(env.V1.Signatures, sep10Sign(client, hash))
	}
	return env
}

func sep10Sign(account sep10TestAccount, hash [32]byte) xdr.DecoratedSignature {
	sig := ed25519.Sign(account.private, hash[:])
	var hint xdr.SignatureHint
	copy(hint[:], account.public[len(account.public)-4:])
	return xdr.DecoratedSignature{Hint: hint, Signature: xdr.Signature(sig)}
}

func TestAssertSEP10ChallengePasses(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{skipClientSig: true})

	tb := focustest.New()
	if !focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase) {
		t.Fatalf("AssertSEP10Challenge() = false, want true; errors: %v", tb.Errors)
	}

	tb2 := focustest.New()
	require.SEP10Challenge(tb2, envelope, server.address, "example.com", sep10Passphrase)
	if tb2.Failed() {
		t.Errorf("require.SEP10Challenge() failed: %v", tb2.Errors)
	}
}

func TestAssertSEP10ChallengeWithClientSignature(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{})

	tb := focustest.New()
	if !focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase,
		focus.WithSEP10ClientAccount(client.address)) {
		t.Fatalf("AssertSEP10Challenge() = false, want true; errors: %v", tb.Errors)
	}

	tb2 := focustest.New()
	if focus.AssertSEP10Challenge(tb2, envelope, server.address, "example.com", sep10Passphrase,
		focus.WithSEP10ClientAccount(newSEP10TestAccount(t).address)) {
		t.Fatal("AssertSEP10Challenge() = true against the wrong client account")
	}
}

func TestAssertSEP10ChallengeWithWebAuthDomain(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client,
		sep10ChallengeOptions{webAuthDomain: "auth.example.com", skipClientSig: true})

	tb := focustest.New()
	if !focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase,
		focus.WithSEP10WebAuthDomain("auth.example.com")) {
		t.Fatalf("AssertSEP10Challenge() = false, want true; errors: %v", tb.Errors)
	}

	tb2 := focustest.New()
	if focus.AssertSEP10Challenge(tb2, envelope, server.address, "example.com", sep10Passphrase,
		focus.WithSEP10WebAuthDomain("wrong.example.com")) {
		t.Fatal("AssertSEP10Challenge() = true for the wrong web_auth_domain")
	}
}

func TestAssertSEP10ChallengeWithNow(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{skipClientSig: true})

	tb := focustest.New()
	inWindow := time.Unix(1_700_000_100, 0).UTC()
	if !focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase,
		focus.WithSEP10Now(inWindow)) {
		t.Fatalf("AssertSEP10Challenge() = false, want true; errors: %v", tb.Errors)
	}

	tb2 := focustest.New()
	tooLate := time.Unix(1_800_000_000, 0).UTC()
	if focus.AssertSEP10Challenge(tb2, envelope, server.address, "example.com", sep10Passphrase,
		focus.WithSEP10Now(tooLate)) {
		t.Fatal("AssertSEP10Challenge() = true for a time outside the window")
	}
	if !strings.Contains(tb2.Output(), "outside") {
		t.Errorf("failure does not mention the time being outside the window:\n%s", tb2.Output())
	}
}

func TestAssertSEP10ChallengeWithMemoID(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	id := xdr.Uint64(42)
	memo := xdr.Memo{Type: xdr.MemoTypeMemoId, Id: &id}
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{memo: &memo, skipClientSig: true})

	tb := focustest.New()
	if !focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase,
		focus.WithSEP10MemoID(42)) {
		t.Fatalf("AssertSEP10Challenge() = false, want true; errors: %v", tb.Errors)
	}

	tb2 := focustest.New()
	if focus.AssertSEP10Challenge(tb2, envelope, server.address, "example.com", sep10Passphrase,
		focus.WithSEP10MemoID(43)) {
		t.Fatal("AssertSEP10Challenge() = true for the wrong memo ID")
	}
}

func TestAssertSEP10ChallengeFailsOnNonzeroSequence(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{tamperSeqNum: true, skipClientSig: true})

	tb := focustest.New()
	if focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase) {
		t.Fatal("AssertSEP10Challenge() = true for a nonzero sequence number")
	}
	if !strings.Contains(tb.Output(), "sequence number") {
		t.Errorf("failure does not mention the sequence number:\n%s", tb.Output())
	}
}

func TestAssertSEP10ChallengeFailsOnMissingFirstOperation(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{omitFirstOp: true, skipClientSig: true})

	tb := focustest.New()
	if focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase) {
		t.Fatal("AssertSEP10Challenge() = true with no manage_data operation")
	}
	if !strings.Contains(tb.Output(), "no operations") {
		t.Errorf("failure does not mention the missing operation:\n%s", tb.Output())
	}
}

func TestAssertSEP10ChallengeFailsOnWrongHomeDomain(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{homeDomain: "example.com", skipClientSig: true})

	tb := focustest.New()
	if focus.AssertSEP10Challenge(tb, envelope, server.address, "different.com", sep10Passphrase) {
		t.Fatal("AssertSEP10Challenge() = true for the wrong home domain")
	}
	if !strings.Contains(tb.Output(), "manage_data key") {
		t.Errorf("failure does not mention the manage_data key:\n%s", tb.Output())
	}
}

func TestAssertSEP10ChallengeFailsOnShortNonce(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{nonceLen: 10, skipClientSig: true})

	tb := focustest.New()
	if focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase) {
		t.Fatal("AssertSEP10Challenge() = true for a short random nonce")
	}
	if !strings.Contains(tb.Output(), "random bytes") {
		t.Errorf("failure does not mention the nonce length:\n%s", tb.Output())
	}
}

func TestAssertSEP10ChallengeFailsOnMissingServerSignature(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{skipServerSig: true, skipClientSig: true})

	tb := focustest.New()
	if focus.AssertSEP10Challenge(tb, envelope, server.address, "example.com", sep10Passphrase) {
		t.Fatal("AssertSEP10Challenge() = true with no server signature")
	}
	if !strings.Contains(tb.Output(), "no signature on the transaction verifies") {
		t.Errorf("failure does not mention the missing signature:\n%s", tb.Output())
	}
}

func TestAssertSEP10ChallengeFailsOnWrongServerAccount(t *testing.T) {
	t.Parallel()
	server := newSEP10TestAccount(t)
	client := newSEP10TestAccount(t)
	envelope := sep10Challenge(t, server, client, sep10ChallengeOptions{skipClientSig: true})

	other := newSEP10TestAccount(t)
	tb := focustest.New()
	if focus.AssertSEP10Challenge(tb, envelope, other.address, "example.com", sep10Passphrase) {
		t.Fatal("AssertSEP10Challenge() = true against the wrong server account")
	}
}

func TestAssertSEP10ChallengeNeverPanics(t *testing.T) {
	t.Parallel()
	tb := focustest.New()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("AssertSEP10Challenge panicked: %v", r)
		}
	}()
	focus.AssertSEP10Challenge(tb, "not valid XDR at all", "G...", "example.com", sep10Passphrase)
}
