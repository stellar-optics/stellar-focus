package focus

import (
	"crypto/ed25519"
	"fmt"
	"time"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// SEP-10 (https://github.com/stellar/stellar-protocol/blob/master/ecosystem/sep-0010.md)
// is how a wallet proves control of an account to a web service without ever
// handing the service a signing key: the service builds a throwaway
// "challenge" transaction that can never be submitted to the network,
// signs it with its own server key, and asks the wallet to sign it back.
// The challenge's shape is fixed by the SEP, and an auth service that gets a
// field wrong — the wrong sequence number, a manage_data key that does not
// match the domain, a client that can resubmit someone else's challenge —
// has a real vulnerability, not a cosmetic one.
//
// AssertSEP10Challenge checks that shape directly against the envelope a
// test already holds, the same way the rest of this package checks any
// other transaction, rather than asking a test to reimplement the SEP by
// hand.

// sep10ClientKeyOption and sep10WebAuthDomainOption are not focus.Option
// values: they are SEP-10–specific, used by exactly one assertion, and a
// generic focus.Option would let them silently do nothing when passed to
// any other assertion. SEP10Option keeps that mistake from compiling.

// SEP10Option configures AssertSEP10Challenge.
type SEP10Option func(*sep10Config)

type sep10Config struct {
	clientAccount    string
	webAuthDomain    string
	now              time.Time
	memo             *uint64
	maxTimeBoundSlop time.Duration
}

// WithSEP10ClientAccount additionally requires that clientAccount ("G…" or
// "M…") has also signed the challenge, matching the signed response a
// wallet sends back to the auth service — rather than the challenge the
// service first issues, which only the server has signed.
func WithSEP10ClientAccount(clientAccount string) SEP10Option {
	return func(c *sep10Config) { c.clientAccount = clientAccount }
}

// WithSEP10WebAuthDomain requires a second manage_data operation naming
// "web_auth_domain", whose value must equal webAuthDomain. SEP-10 requires
// this operation whenever the service hosting the challenge differs from
// homeDomain, to bind the challenge to the service that issued it as well
// as to the account it is issued for.
func WithSEP10WebAuthDomain(webAuthDomain string) SEP10Option {
	return func(c *sep10Config) { c.webAuthDomain = webAuthDomain }
}

// WithSEP10Now checks the challenge's time bounds against now instead of
// the moment the assertion runs, so a test with a fixed clock gets a
// deterministic result regardless of when it happens to run.
func WithSEP10Now(now time.Time) SEP10Option {
	return func(c *sep10Config) { c.now = now }
}

// WithSEP10MemoID requires the transaction's memo to be a MEMO_ID equal to
// id, the form SEP-10 uses to disambiguate a shared custodial account
// signing on behalf of one of its users.
func WithSEP10MemoID(id uint64) SEP10Option {
	return func(c *sep10Config) { c.memo = &id }
}

func newSEP10Config(opts []SEP10Option) *sep10Config {
	c := &sep10Config{maxTimeBoundSlop: 0}
	for _, o := range opts {
		o(c)
	}
	return c
}

// sep10RandomNonceLength is the length, in bytes, SEP-10 requires of the
// first manage_data operation's value: 48 bytes of random data, base64
// encoded by the time it is read back out of a JSON challenge response but
// stored on the wire as the raw 48 bytes.
const sep10RandomNonceLength = 48

// AssertSEP10Challenge checks that envelope is a well-formed SEP-10
// challenge transaction for homeDomain, issued by serverAccount
// ("G…"), on the network identified by networkPassphrase.
//
// Checked unconditionally:
//
//   - The sequence number is 0 (SEP-10, "Transaction"): a challenge must
//     never be submittable to the network, which a nonzero sequence number
//     would risk if the service's safeguards elsewhere ever failed.
//   - The transaction's source account is serverAccount, and its first
//     operation is manage_data, sourced from the client account being
//     challenged, naming "<homeDomain> auth" with a 48-byte random value
//     (SEP-10, "Operations"). The client account is read from that
//     operation when WithSEP10ClientAccount is not given.
//   - Time bounds are present, with a MaxTime strictly after MinTime
//     (SEP-10, "Transaction": "reasonable validity period").
//   - serverAccount's signature verifies against the transaction hash for
//     networkPassphrase (SEP-10, "Verifying the Challenge Transaction",
//     step 1: "The transaction's signatures contain exactly one signature
//     from the server account signing on the home domain").
//
// Checked when configured:
//
//   - WithSEP10WebAuthDomain requires and checks a second manage_data
//     operation naming "web_auth_domain" (SEP-10, "Verifying the Challenge
//     Transaction", step 6).
//   - WithSEP10ClientAccount additionally requires and verifies a signature
//     from that account (SEP-10, "Verifying the Challenge Transaction",
//     step 8: the signed response must be signed by the client's account).
//   - WithSEP10Now checks the time bounds against a given instant instead
//     of wall-clock time (SEP-10, "Verifying the Challenge Transaction",
//     step 4: "currentTime is between minTime and maxTime").
//   - WithSEP10MemoID requires a MEMO_ID memo matching a given value
//     (SEP-10, "Verifying the Challenge Transaction", step 9).
func AssertSEP10Challenge(
	t TB, envelope Value, serverAccount, homeDomain, networkPassphrase string, opts ...SEP10Option,
) bool {
	t.Helper()
	const assertion = "AssertSEP10Challenge"
	cfg := newSEP10Config(opts)

	return SafeExec(t, assertion, func() bool {
		env, _, ok := envelopeFrom(t, assertion, envelope)
		if !ok {
			return false
		}

		var result sep10Result
		if !guard(t, assertion, func() {
			result = checkSEP10Challenge(env, serverAccount, homeDomain, networkPassphrase, cfg)
		}) {
			return false
		}

		if len(result.failures) == 0 {
			return true
		}
		for _, f := range result.failures {
			t.Errorf("%s: %s\n  %s", assertion, f.problem, f.clause)
		}
		return false
	})
}

// sep10Failure is one violated rule, with the clause of the SEP it violates
// so a reader can go straight to the spec rather than guess at intent.
type sep10Failure struct {
	problem string
	clause  string
}

type sep10Result struct {
	failures []sep10Failure
}

func (r *sep10Result) fail(clause, format string, args ...any) {
	r.failures = append(r.failures, sep10Failure{problem: fmt.Sprintf(format, args...), clause: clause})
}

// checkSEP10Challenge runs every rule against env. It calls generated
// accessors, so it must run behind guard.
func checkSEP10Challenge(
	env *xdr.TransactionEnvelope, serverAccount, homeDomain, networkPassphrase string, cfg *sep10Config,
) sep10Result {
	var r sep10Result

	if env.SeqNum() != 0 {
		r.fail("SEP-10 \"Transaction\": the sequence number must be 0.",
			"sequence number is %d, want 0", env.SeqNum())
	}

	sourceAccount := env.SourceAccount()
	gotSource, err := sourceAccount.GetAddress()
	if err != nil {
		r.fail("SEP-10 \"Transaction\": the source account must be the server's signing key.",
			"the transaction source account could not be read: %v", err)
	} else if gotSource != serverAccount {
		r.fail("SEP-10 \"Transaction\": the source account must be the server's signing key.",
			"source account is %s, want the server account %s", shorten(gotSource), shorten(serverAccount))
	}

	ops := env.Operations()
	clientAccount := checkSEP10FirstOperation(&r, ops, homeDomain, cfg.clientAccount)
	checkSEP10WebAuthDomainOperation(&r, ops, cfg.webAuthDomain)
	checkSEP10TimeBounds(&r, env, cfg)
	checkSEP10Memo(&r, env, cfg)
	checkSEP10ServerSignature(&r, env, serverAccount, networkPassphrase)
	if cfg.clientAccount != "" {
		checkSEP10ClientSignature(&r, env, clientAccount, networkPassphrase)
	}

	return r
}

// checkSEP10FirstOperation checks the one operation every SEP-10 challenge
// must carry, and returns the client account it names, for the signature
// check that follows — preferring the account an operation names over the
// one a caller configured, since a mismatch between the two is itself a
// finding this assertion should report, not silently resolve.
func checkSEP10FirstOperation(r *sep10Result, ops []xdr.Operation, homeDomain, wantClient string) string {
	const clause = "SEP-10 \"Operations\": the first operation must be manage_data, " +
		"naming \"<home domain> auth\" with a 48-byte random value, sourced from the client account."

	if len(ops) == 0 {
		r.fail(clause, "the transaction has no operations")
		return wantClient
	}
	op := ops[0]
	if op.Body.Type != xdr.OperationTypeManageData {
		r.fail(clause, "the first operation is %s, want manage_data", op.Body.Type)
		return wantClient
	}
	md := op.Body.ManageDataOp
	if md == nil {
		r.fail(clause, "the first operation carries no manage_data payload")
		return wantClient
	}

	wantKey := homeDomain + " auth"
	if string(md.DataName) != wantKey {
		r.fail(clause, "the manage_data key is %q, want %q", md.DataName, wantKey)
	}
	if md.DataValue == nil || len(*md.DataValue) != sep10RandomNonceLength {
		gotLen := 0
		if md.DataValue != nil {
			gotLen = len(*md.DataValue)
		}
		r.fail(clause, "the manage_data value is %d byte(s), want %d random bytes", gotLen, sep10RandomNonceLength)
	}

	gotClient := ""
	if op.SourceAccount != nil {
		if addr, err := op.SourceAccount.GetAddress(); err == nil {
			gotClient = addr
		}
	}
	if gotClient == "" {
		r.fail(clause, "the first operation names no source account, so there is no client account to check")
	} else if wantClient != "" && gotClient != wantClient {
		r.fail(clause, "the first operation's source account is %s, want the client account %s",
			shorten(gotClient), shorten(wantClient))
	}
	if gotClient != "" {
		return gotClient
	}
	return wantClient
}

// checkSEP10WebAuthDomainOperation checks the optional second operation
// SEP-10 requires when the auth service's own domain differs from the home
// domain being authenticated for.
func checkSEP10WebAuthDomainOperation(r *sep10Result, ops []xdr.Operation, want string) {
	if want == "" {
		return
	}
	const clause = "SEP-10 \"Verifying the Challenge Transaction\", step 6: a second manage_data " +
		"operation naming \"web_auth_domain\" must carry the auth service's own domain."

	for _, op := range ops[minInt(1, len(ops)):] {
		if op.Body.Type != xdr.OperationTypeManageData || op.Body.ManageDataOp == nil {
			continue
		}
		md := op.Body.ManageDataOp
		if string(md.DataName) != "web_auth_domain" {
			continue
		}
		got := ""
		if md.DataValue != nil {
			got = string(*md.DataValue)
		}
		if got != want {
			r.fail(clause, "web_auth_domain is %q, want %q", got, want)
		}
		return
	}
	r.fail(clause, "no manage_data operation names \"web_auth_domain\"")
}

// checkSEP10TimeBounds checks that the challenge has a sane, present
// validity window, and that it covers cfg.now when a clock was given.
func checkSEP10TimeBounds(r *sep10Result, env *xdr.TransactionEnvelope, cfg *sep10Config) {
	const presentClause = "SEP-10 \"Transaction\": the transaction must declare a time-bounded " +
		"validity period."
	tb := env.TimeBounds()
	if tb == nil {
		r.fail(presentClause, "the transaction declares no time bounds")
		return
	}
	if int64(tb.MaxTime) <= int64(tb.MinTime) {
		r.fail(presentClause, "max time %d is not after min time %d", tb.MaxTime, tb.MinTime)
	}
	if cfg.now.IsZero() {
		return
	}
	const nowClause = "SEP-10 \"Verifying the Challenge Transaction\", step 4: the current time " +
		"must be within the transaction's time bounds."
	now := cfg.now.Unix()
	if now < int64(tb.MinTime) || now > int64(tb.MaxTime) {
		r.fail(nowClause, "the given time %s is outside [%s, %s]",
			cfg.now.UTC().Format(time.RFC3339), formatTime(int64(tb.MinTime)), formatTime(int64(tb.MaxTime)))
	}
}

// checkSEP10Memo checks the optional MEMO_ID SEP-10 allows for a custodial
// service signing on behalf of one of several users sharing an account.
func checkSEP10Memo(r *sep10Result, env *xdr.TransactionEnvelope, cfg *sep10Config) {
	if cfg.memo == nil {
		return
	}
	const clause = "SEP-10 \"Verifying the Challenge Transaction\", step 9: a configured memo " +
		"must be a MEMO_ID matching the expected value."
	memo := env.Memo()
	if memo.Type != xdr.MemoTypeMemoId || memo.Id == nil {
		r.fail(clause, "the memo is %s, want a MEMO_ID", memo.Type)
		return
	}
	if uint64(*memo.Id) != *cfg.memo {
		r.fail(clause, "the memo ID is %d, want %d", uint64(*memo.Id), *cfg.memo)
	}
}

// checkSEP10ServerSignature verifies that serverAccount signed the
// transaction. A challenge the server itself never signed could not have
// come from it.
func checkSEP10ServerSignature(r *sep10Result, env *xdr.TransactionEnvelope, serverAccount, passphrase string) {
	const clause = "SEP-10 \"Verifying the Challenge Transaction\", step 1: the server account " +
		"must have signed the challenge."
	verifySEP10Signature(r, env, serverAccount, passphrase, clause)
}

// checkSEP10ClientSignature verifies that clientAccount signed the
// transaction, for the signed response a wallet returns to the service.
func checkSEP10ClientSignature(r *sep10Result, env *xdr.TransactionEnvelope, clientAccount, passphrase string) {
	if clientAccount == "" {
		return
	}
	const clause = "SEP-10 \"Verifying the Challenge Transaction\", step 8: the client account " +
		"must have signed the response."
	verifySEP10Signature(r, env, clientAccount, passphrase, clause)
}

// verifySEP10Signature checks that account's Ed25519 key produced one of
// the envelope's signatures over the transaction hash for passphrase.
func verifySEP10Signature(r *sep10Result, env *xdr.TransactionEnvelope, account, passphrase, clause string) {
	raw, err := strkey.Decode(strkey.VersionByteAccountID, account)
	if err != nil {
		r.fail(clause, "%s is not a valid account address: %v", account, err)
		return
	}
	pub := ed25519.PublicKey(raw)

	hash, err := network.HashTransactionInEnvelope(*env, passphrase)
	if err != nil {
		r.fail(clause, "the transaction hash could not be computed: %v", err)
		return
	}

	for _, sig := range env.Signatures() {
		if ed25519.Verify(pub, hash[:], []byte(sig.Signature)) {
			return
		}
	}
	r.fail(clause, "no signature on the transaction verifies against %s", shorten(account))
}

// minInt is a small local helper so this file needs no extra import for a
// two-argument minimum.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
