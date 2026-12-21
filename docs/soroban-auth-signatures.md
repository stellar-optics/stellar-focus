# Soroban Authorization Signature Verification

`focus.AssertSorobanAuthSignatures` verifies every address-based `xdr.SorobanAuthorizationEntry` against a `networkPassphrase`:

- Constructs `xdr.HashIdPreimageSorobanAuthorization` with `network.ID(networkPassphrase)`, `Nonce`, `SignatureExpirationLedger`, and `RootInvocation`.
- Hashes the XDR preimage with SHA-256 and verifies the Ed25519 signature(s).
- Optionally checks `SignatureExpirationLedger >= CurrentLedger` when `CurrentLedger > 0`.
- Supports `SkipSignatureCheck: true` in `SorobanAuthSignatureOptions` for volatile captures.
