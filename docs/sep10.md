# SEP-10 Challenge Transaction Assertions

`focus.AssertSEP10Challenge` validates a SEP-10 challenge `xdr.TransactionEnvelope` against the SEP-10 specification:

- **Sequence number**: must be `0` (SEP-10 §2.1).
- **Transaction source account**: must match `ServerAccountID` (SEP-10 §2.1).
- **Time bounds**: must be non-zero and valid at `Now` (defaults to `time.Now()`) (SEP-10 §2.1).
- **First operation**: `ManageData` sourced from `ClientAccountID`, key `<HomeDomain> auth`, with a 64-byte nonce value (SEP-10 §2.1).
- **Subsequent operations**: `ManageData` sourced from `ServerAccountID`, including `web_auth_domain` when `WebAuthDomain` is set (SEP-10 §2.1).
- **Signatures**: valid Ed25519 signature from `ServerAccountID` (SEP-10 §2.1), and from `ClientAccountID` when `RequireClientSignature` is `true` (SEP-10 §3.1).
