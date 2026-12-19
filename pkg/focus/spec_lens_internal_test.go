package focus

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// transferFunctionSpec declares transfer(to: address, amount: i128).
func transferFunctionSpec() []xdr.ScSpecEntry {
	return []xdr.ScSpecEntry{{
		Kind: xdr.ScSpecEntryKindScSpecEntryFunctionV0,
		FunctionV0: &xdr.ScSpecFunctionV0{
			Name: "transfer",
			Inputs: []xdr.ScSpecFunctionInputV0{
				{Name: "to", Type: xdr.ScSpecTypeDef{Type: xdr.ScSpecTypeScSpecTypeAddress}},
				{Name: "amount", Type: xdr.ScSpecTypeDef{Type: xdr.ScSpecTypeScSpecTypeI128}},
			},
		},
	}}
}

// sorobanWasm builds a module whose contractspecv0 section holds the entries
// back to back, the way the Soroban toolchain writes it.
func sorobanWasm(t *testing.T, entries []xdr.ScSpecEntry) []byte {
	t.Helper()
	var payload bytes.Buffer
	for _, e := range entries {
		if _, err := xdr.Marshal(&payload, e); err != nil {
			t.Fatal(err)
		}
	}
	leb := func(w *bytes.Buffer, v uint64) {
		for {
			b := byte(v & 0x7f)
			v >>= 7
			if v != 0 {
				b |= 0x80
			}
			w.WriteByte(b)
			if v == 0 {
				return
			}
		}
	}
	var content bytes.Buffer
	name := "contractspecv0"
	leb(&content, uint64(len(name)))
	content.WriteString(name)
	content.Write(payload.Bytes())

	var module bytes.Buffer
	module.WriteString("\x00asm")
	module.Write([]byte{1, 0, 0, 0})
	module.WriteByte(0)
	leb(&module, uint64(content.Len()))
	module.Write(content.Bytes())
	return module.Bytes()
}

// transferInvocation is an envelope calling transfer(to, amount).
func transferInvocation(t *testing.T, amount int64) string {
	t.Helper()
	var contract xdr.ContractId
	contract[0] = 7
	var key xdr.Uint256
	key[0] = 9
	to := xdr.ScAddress{
		Type:      xdr.ScAddressTypeScAddressTypeAccount,
		AccountId: &xdr.AccountId{Type: xdr.PublicKeyTypePublicKeyTypeEd25519, Ed25519: &key},
	}
	parts := xdr.Int128Parts{Lo: xdr.Uint64(amount)}
	env := xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTx,
		V1: &xdr.TransactionV1Envelope{Tx: xdr.Transaction{
			SourceAccount: xdr.MuxedAccount{Type: xdr.CryptoKeyTypeKeyTypeEd25519, Ed25519: &key},
			Fee:           100,
			SeqNum:        1,
			Cond:          xdr.Preconditions{Type: xdr.PreconditionTypePrecondNone},
			Memo:          xdr.Memo{Type: xdr.MemoTypeMemoNone},
			Operations: []xdr.Operation{{Body: xdr.OperationBody{
				Type: xdr.OperationTypeInvokeHostFunction,
				InvokeHostFunctionOp: &xdr.InvokeHostFunctionOp{HostFunction: xdr.HostFunction{
					Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
					InvokeContract: &xdr.InvokeContractArgs{
						ContractAddress: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &contract},
						FunctionName:    "transfer",
						Args: []xdr.ScVal{
							{Type: xdr.ScValTypeScvAddress, Address: &to},
							{Type: xdr.ScValTypeScvI128, I128: &parts},
						},
					},
				}},
			}}},
		}},
	}
	raw, err := env.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return base64Encode(raw)
}

func renderNode(t *testing.T, v *lens.Value) string {
	t.Helper()
	b, err := json.Marshal(v.Node)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSpecRendersLikeLensDecodeSpec checks focus and `lens decode --spec`
// read the same specification out of the same contract and name the parts
// of a value identically: the pipeline the lens command runs
// (ParseContractSpec of the module, ApplyToValue of the decoded value) and
// the one focus runs (ContractSpec, then the spec index every spec-aware
// assertion builds) end in the same tree.
func TestSpecRendersLikeLensDecodeSpec(t *testing.T) {
	t.Parallel()
	wasm := sorobanWasm(t, transferFunctionSpec())
	payload := transferInvocation(t, 100)

	// What lens decode --spec does.
	lensSpec, err := lens.ParseContractSpec(wasm)
	if err != nil {
		t.Fatalf("lens.ParseContractSpec: %v", err)
	}
	fromLens, err := lens.DecodeAs(payload, "TransactionEnvelope")
	if err != nil {
		t.Fatal(err)
	}
	lensSpec.ApplyToValue(fromLens)

	// What focus does.
	entries, err := ContractSpec(wasm)
	if err != nil {
		t.Fatalf("ContractSpec: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("ContractSpec read %d entries from a Soroban-format module, want 1", len(entries))
	}
	plain, err := lens.DecodeAs(payload, "TransactionEnvelope")
	if err != nil {
		t.Fatal(err)
	}
	fromFocus, err := lens.DecodeAs(payload, "TransactionEnvelope")
	if err != nil {
		t.Fatal(err)
	}
	newSpecIndex(entries).cs.ApplyToValue(fromFocus)

	if got, want := renderNode(t, fromFocus), renderNode(t, fromLens); got != want {
		t.Errorf("focus and lens render the value differently:\nfocus: %s\nlens:  %s", got, want)
	}
	if renderNode(t, fromFocus) == renderNode(t, plain) {
		t.Error("the specification named nothing")
	}
}
