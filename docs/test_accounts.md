# Deterministic test accounts

`focus.TestAccount(name)` derives a full Stellar keypair deterministically
from a name string. The same name always produces the same keypair, on every
platform, in every run — there is no randomness.

```go
alice := focus.TestAccount("alice")
bob := focus.TestAccount("bob")

env := envelopeForPayment(alice, bob.FromAddress(), 100_0000000)
```

Need only the address, not the ability to sign? Use `focus.TestAccountAddress`:

```go
dest := focus.TestAccountAddress("bob")
```

## Why not a random key, or a pasted strkey?

- A random key makes a fixture non-deterministic: the same test produces a
  different envelope on every run, which breaks byte-for-byte golden-file
  comparison and makes a flaky failure impossible to reproduce.
- A pasted strkey risks being — or looking like — a real secret seed. Review
  cannot tell a throwaway testnet key from a live one just by reading it.

`TestAccount` solves both: the key is reproducible, and it is visibly derived
from a short, readable name rather than copied from somewhere.

## Never use this for real funds

The derivation is public (a fixed HMAC-SHA256 over the name, published in
this package's source). Anyone who knows or guesses `name` can recompute the
same secret key. Treat every `TestAccount` keypair as having **no** real
secret, on any network, including testnet accounts you intend to keep.

If you need an account that must stay yours — even on testnet — use
`keypair.Random()` from the Stellar SDK instead and manage the secret like
any other credential.
