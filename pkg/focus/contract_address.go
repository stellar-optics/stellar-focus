package focus

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// A contract's address is not chosen, it is derived: the SHA-256 of a
// HashIDPreimage holding the network id and a ContractIdPreimage, which is
// either a deployer address with a salt or the asset a Stellar Asset Contract
// wraps. Factories and deployment scripts depend on that being deterministic,
// and a wrong salt or a wrong network gives a perfectly valid address for a
// contract that is not there.
//
// Everything in this file is arithmetic on values the test already holds, so
// it needs no network call. The one thing an envelope does not carry is the
// network it was signed for, which is why the passphrase is always explicit.

// errNoPassphrase explains a missing network passphrase. It is worded for the
// person who has to fix it, because the value is never in the XDR and so
// cannot be defaulted.
var errNoPassphrase = errors.New("a contract address depends on the network it is deployed to, " +
	"and no network passphrase was given; pass " +
	"focus.WithNetworkPassphrase(network.TestNetworkPassphrase), or " +
	"focus.WithNetworkPassphrase(fixture.Passphrase()) for a captured golden fixture")

// ContractAddress derives the strkey "C…" address of the contract a
// ContractIdPreimage creates on the network with the given passphrase.
//
// The preimage is the one a create-contract host function carries. For the two
// forms it takes, ContractAddressFromDeployer and ContractAddressForAsset build
// it from the values a test usually has instead.
func ContractAddress(preimage xdr.ContractIdPreimage, passphrase string) (string, error) {
	if strings.TrimSpace(passphrase) == "" {
		return "", errNoPassphrase
	}

	// The generated encoder dereferences the union arm, so a preimage built by
	// hand without one has to be refused here rather than panic there.
	switch preimage.Type {
	case xdr.ContractIdPreimageTypeContractIdPreimageFromAddress:
		if preimage.FromAddress == nil {
			return "", errors.New("the contract id preimage is from an address but carries no address arm")
		}
	case xdr.ContractIdPreimageTypeContractIdPreimageFromAsset:
		if preimage.FromAsset == nil {
			return "", errors.New("the contract id preimage is from an asset but carries no asset arm")
		}
	default:
		return "", fmt.Errorf("unknown contract id preimage type %d", preimage.Type)
	}

	raw, err := xdr.HashIdPreimage{
		Type: xdr.EnvelopeTypeEnvelopeTypeContractId,
		ContractId: &xdr.HashIdPreimageContractId{
			NetworkId:          xdr.Hash(sha256.Sum256([]byte(passphrase))),
			ContractIdPreimage: preimage,
		},
	}.MarshalBinary()
	if err != nil {
		return "", fmt.Errorf("encoding the contract id preimage: %w", err)
	}
	return contractIDString(xdr.ContractId(sha256.Sum256(raw)))
}

// ContractAddressFromDeployer derives the address of the contract that deployer
// creates with the given salt.
//
// deployer is the strkey account ("G…") or, for a factory, contract ("C…")
// address that deploys the contract. The WASM hash and the constructor
// arguments play no part in the address.
func ContractAddressFromDeployer(deployer string, salt [32]byte, passphrase string) (string, error) {
	value, ok := scAddressValue(strings.TrimSpace(deployer))
	if !ok {
		return "", fmt.Errorf("deployer %q is not a strkey account (G…) or contract (C…) address", deployer)
	}
	return ContractAddress(xdr.ContractIdPreimage{
		Type: xdr.ContractIdPreimageTypeContractIdPreimageFromAddress,
		FromAddress: &xdr.ContractIdPreimageFromAddress{
			Address: *value.Address,
			Salt:    xdr.Uint256(salt),
		},
	}, passphrase)
}

// ContractAddressForAsset derives the address of an asset's Stellar Asset
// Contract.
//
// asset accepts "native" (or "XLM"), a "CODE:ISSUER" string, or an xdr.Asset.
func ContractAddressForAsset(asset Value, passphrase string) (string, error) {
	spec, resolved, ok, err := resolveAssetForEvent(asset)
	if err != nil {
		return "", fmt.Errorf("reading the asset: %w", err)
	}
	if !ok {
		return "", fmt.Errorf("asset %s has no Stellar Asset Contract address that can be derived; "+
			`pass "native", a "CODE:ISSUER" string or an xdr.Asset`, spec.id)
	}
	return ContractAddress(xdr.ContractIdPreimage{
		Type:      xdr.ContractIdPreimageTypeContractIdPreimageFromAsset,
		FromAsset: &resolved,
	}, passphrase)
}

// AssertContractCreatedAt checks that a transaction creates a contract at
// wantAddress.
//
// envelopeOrMeta is either half of the deployment:
//
//   - a TransactionEnvelope, whose create-contract operations (both the
//     original form and the one with constructor arguments) name the preimage
//     the address is derived from. This checks a deployment before it is
//     submitted, and needs WithNetworkPassphrase, because the envelope does not
//     say which network it is for.
//   - a TransactionMeta, whose ledger changes hold the instance entry of every
//     contract the transaction created. This covers contracts a factory
//     deployed from inside a call, which the envelope does not list, and needs
//     no passphrase.
//
// A failure lists the contracts that are created, with the deployer and salt
// each address came from. When wantAddress is what the same preimage gives on
// another public network, the failure says so, since a mixed-up passphrase is
// otherwise indistinguishable from a wrong salt.
func AssertContractCreatedAt(t TestingT, envelopeOrMeta Value, wantAddress string, opts ...Option) bool {
	t.Helper()
	cfg := newConfig(opts...)
	assertion := cfg.assertionName("AssertContractCreatedAt")

	want := strings.TrimSpace(wantAddress)
	if _, err := strkey.Decode(strkey.VersionByteContract, want); err != nil {
		t.Errorf("%s: wantAddress %q is not a strkey contract (C…) address: %v",
			assertion, wantAddress, err)
		return false
	}

	var (
		envelope *xdr.TransactionEnvelope
		readErr  error
	)
	if !guard(t, assertion, func() { envelope, readErr = envelopeOrNil(envelopeOrMeta) }) {
		return false
	}
	if readErr != nil {
		t.Errorf("%s: %v", assertion, readErr)
		return false
	}
	if envelope == nil {
		return contractCreatedInMeta(t, assertion, envelopeOrMeta, want)
	}
	return contractCreatedByEnvelope(t, assertion, envelope, want, cfg.networkPassphrase)
}

// envelopeOrNil reads a value as an envelope, returning nil when it is a
// transaction meta instead.
func envelopeOrNil(v Value) (*xdr.TransactionEnvelope, error) {
	decoded, envErr := coerce(v, "TransactionEnvelope")
	if envErr == nil {
		envelope, ok := decoded.Raw.(*xdr.TransactionEnvelope)
		if !ok {
			return nil, fmt.Errorf("value is a %s, want a TransactionEnvelope or TransactionMeta", decoded.Type)
		}
		return envelope, nil
	}
	if _, metaErr := coerce(v, "TransactionMeta"); metaErr != nil {
		return nil, fmt.Errorf("value could not be read as a TransactionEnvelope (%w) or as a TransactionMeta (%w)",
			envErr, metaErr)
	}
	return nil, nil
}

// contractCreation is one create-contract operation.
type contractCreation struct {
	opIndex  int
	preimage xdr.ContractIdPreimage
	address  string
}

func contractCreatedByEnvelope(t TB, assertion string, envelope *xdr.TransactionEnvelope, want, passphrase string) bool {
	t.Helper()

	if strings.TrimSpace(passphrase) == "" {
		t.Errorf("%s: %v", assertion, errNoPassphrase)
		return false
	}

	var (
		created []contractCreation
		message string
		err     error
	)
	if !guard(t, assertion, func() {
		created, err = contractCreations(envelope, passphrase)
		if err != nil {
			return
		}
		for _, c := range created {
			if c.address == want {
				return
			}
		}
		message = describeContractCreations(created, want, passphrase)
	}) {
		return false
	}
	if err != nil {
		t.Errorf("%s: %v", assertion, err)
		return false
	}
	if message == "" {
		return true
	}
	t.Errorf("%s: %s", assertion, message)
	return false
}

// contractCreations lists the contracts an envelope's operations create. It
// calls generated accessors, so it must run behind guard.
func contractCreations(envelope *xdr.TransactionEnvelope, passphrase string) ([]contractCreation, error) {
	var out []contractCreation
	for i, op := range envelope.Operations() {
		if op.Body.InvokeHostFunctionOp == nil {
			continue
		}
		fn := op.Body.InvokeHostFunctionOp.HostFunction

		var preimage xdr.ContractIdPreimage
		if v1, ok := fn.GetCreateContract(); ok {
			preimage = v1.ContractIdPreimage
		} else if v2, ok := fn.GetCreateContractV2(); ok {
			preimage = v2.ContractIdPreimage
		} else {
			continue
		}

		address, err := ContractAddress(preimage, passphrase)
		if err != nil {
			return nil, fmt.Errorf("operation %d: %w", i, err)
		}
		out = append(out, contractCreation{opIndex: i, preimage: preimage, address: address})
	}
	return out, nil
}

// describeContractCreations explains why none of the created contracts is the
// wanted one.
func describeContractCreations(created []contractCreation, want, passphrase string) string {
	if len(created) == 0 {
		return fmt.Sprintf("no operation in this envelope creates a contract, want one at %s\n\n"+
			"  A contract deployed by a factory is created inside the call, so only the\n"+
			"  transaction meta records it; pass the meta to check one.", want)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "no contract is created at %s\n\n", want)
	fmt.Fprintf(&b, "  want  %s\n", want)
	for _, c := range created {
		fmt.Fprintf(&b, "  got   %s  (operation %d, from %s)\n",
			c.address, c.opIndex, describeContractPreimage(c.preimage))
	}
	fmt.Fprintf(&b, "\n  derived for the network %q", passphrase)

	for _, other := range []string{
		network.PublicNetworkPassphrase,
		network.TestNetworkPassphrase,
		network.FutureNetworkPassphrase,
	} {
		if other == passphrase {
			continue
		}
		for _, c := range created {
			if address, err := ContractAddress(c.preimage, other); err == nil && address == want {
				fmt.Fprintf(&b, "\n  → operation %d does create the wanted address on %q; "+
					"the network passphrase is the difference, not the preimage", c.opIndex, other)
			}
		}
	}
	return b.String()
}

// describeContractPreimage names what an address was derived from. The salt is
// printed in full, because comparing it is how a wrong salt is found.
func describeContractPreimage(p xdr.ContractIdPreimage) string {
	if p.FromAsset != nil {
		return "asset " + p.FromAsset.StringCanonical()
	}
	if p.FromAddress == nil {
		return "an empty preimage"
	}
	deployer, err := p.FromAddress.Address.String()
	if err != nil {
		deployer = "<unreadable address>"
	}
	return fmt.Sprintf("deployer %s, salt %s", deployer, hex.EncodeToString(p.FromAddress.Salt[:]))
}

func contractCreatedInMeta(t TB, assertion string, meta Value, want string) bool {
	t.Helper()

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}

	var created []string
	if !guard(t, assertion, func() { created = createdContracts(changes) }) {
		return false
	}
	for _, address := range created {
		if address == want {
			return true
		}
	}

	if len(created) == 0 {
		t.Errorf("%s: this transaction created no contract, want one at %s", assertion, want)
		return false
	}
	t.Errorf("%s: no contract was created at %s\n\n  want  %s\n  got   %s",
		assertion, want, want, strings.Join(created, "\n  got   "))
	return false
}

// createdContracts lists the contracts whose instance entry the changes
// create. An updated or restored instance belongs to a contract that already
// existed, so neither counts. It calls generated accessors, so it must run
// behind guard.
func createdContracts(changes []ledgerChange) []string {
	var out []string
	for _, change := range changes {
		if change.kind != xdr.LedgerEntryChangeTypeLedgerEntryCreated || change.entry == nil {
			continue
		}
		data, ok := change.entry.Data.GetContractData()
		if !ok || data.Key.Type != xdr.ScValTypeScvLedgerKeyContractInstance {
			continue
		}
		if address, err := data.Contract.String(); err == nil {
			out = append(out, address)
		}
	}
	return out
}
