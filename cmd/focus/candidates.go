// This file holds the suggestions `focus assert` makes beyond the envelope's
// own fields: one set per operation, and what the result and the meta show.
//
// A snippet and its check are two spellings of one call, so every builder
// writes them side by side. Values are named the way a person would name them:
// an address as its strkey, a symbol as a string, an integer as a Go integer,
// and base64 XDR only for what has no shorter form. Generated code therefore
// imports nothing but pkg/focus.

package main

import (
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// input names which of the command's inputs a suggestion asserts on.
type input int

const (
	inputTransaction input = iota
	inputResult
	inputMeta
)

// candidate is one suggested assertion: its prompt title, the code it
// generates, and the assertion itself. check runs that assertion against any
// value of the kind input names. The command uses it to offer only what holds,
// and the tests use it to prove a generated assertion also fails, with a
// descriptive diff, on a value it did not come from.
type candidate struct {
	title   string
	snippet string
	input   input
	check   func(t focus.TB, v focus.Value) bool
}

// holding splits the suggestions into those that pass against the inputs they
// were built from and the titles of those that do not.
//
// A suggestion that fails is a gap in focus rather than in the transaction,
// but printing it would hand the user a broken test.
func holding(offered []candidate, inputs map[input]focus.Value) (kept []candidate, dropped []string) {
	for _, c := range offered {
		if err := focus.Check(func(t focus.TB) bool { return c.check(t, inputs[c.input]) }); err != nil {
			dropped = append(dropped, c.title)
			continue
		}
		kept = append(kept, c)
	}
	return kept, dropped
}

// operationCandidates suggests the typed assertion for every operation that
// has one, and the Soroban ones for a contract call.
func operationCandidates(env *xdr.TransactionEnvelope, varName string) []candidate {
	var out []candidate
	for i, op := range env.Operations() {
		add := func(what, snippet string, check func(focus.TB, focus.Value) bool) {
			out = append(out, candidate{
				title:   fmt.Sprintf("operation %d %s", i, what),
				snippet: snippet,
				check:   check,
			})
		}
		// opExpr is how generated code reaches an operation, for the
		// assertions that take one rather than an envelope.
		opExpr := fmt.Sprintf("focus.Operation(t, %s, %d)", varName, i)

		// addOffer covers the three DEX offer operations, which the offer
		// assertions read alike.
		addOffer := func(price xdr.Price, passive bool) {
			n, d := int32(price.N), int32(price.D)
			add("offer price",
				fmt.Sprintf("focus.AssertOfferPriceRatio(t, %s, %d, %d)", opExpr, n, d),
				func(t focus.TB, tx focus.Value) bool {
					return focus.AssertOfferPriceRatio(t, focus.Operation(t, tx, i), n, d)
				})
			add("passive offer",
				fmt.Sprintf("focus.AssertPassiveOffer(t, %s, %t)", opExpr, passive),
				func(t focus.TB, tx focus.Value) bool {
					return focus.AssertPassiveOffer(t, focus.Operation(t, tx, i), passive)
				})
		}

		body := op.Body
		switch {
		case body.PaymentOp != nil:
			account := body.PaymentOp.Destination.ToAccountId()
			dest, amount := account.Address(), int64(body.PaymentOp.Amount)
			asset := body.PaymentOp.Asset.StringCanonical()
			add("payment",
				fmt.Sprintf("focus.AssertPayment(t, %s, %d, %q, %d, %q)", varName, i, dest, amount, asset),
				func(t focus.TB, tx focus.Value) bool {
					return focus.AssertPayment(t, tx, i, dest, amount, asset)
				})

		case body.CreateAccountOp != nil:
			dest := body.CreateAccountOp.Destination.Address()
			balance := int64(body.CreateAccountOp.StartingBalance)
			add("create account",
				fmt.Sprintf("focus.AssertCreateAccount(t, %s, %d, %q, %d)", varName, i, dest, balance),
				func(t focus.TB, tx focus.Value) bool {
					return focus.AssertCreateAccount(t, tx, i, dest, balance)
				})

		case body.ChangeTrustOp != nil:
			line := body.ChangeTrustOp.Line
			if line.Type == xdr.AssetTypeAssetTypePoolShare {
				// AssertChangeTrust names an asset, and a pool has no name.
				continue
			}
			asset, limit := line.ToAsset().StringCanonical(), int64(body.ChangeTrustOp.Limit)
			add("change trust",
				fmt.Sprintf("focus.AssertChangeTrust(t, %s, %d, %q, %d)", varName, i, asset, limit),
				func(t focus.TB, tx focus.Value) bool {
					return focus.AssertChangeTrust(t, tx, i, asset, limit)
				})

		case body.ManageSellOfferOp != nil:
			addOffer(body.ManageSellOfferOp.Price, false)
		case body.ManageBuyOfferOp != nil:
			addOffer(body.ManageBuyOfferOp.Price, false)
		case body.CreatePassiveSellOfferOp != nil:
			addOffer(body.CreatePassiveSellOfferOp.Price, true)

		case body.InvokeHostFunctionOp != nil:
			if call, ok := body.InvokeHostFunctionOp.HostFunction.GetInvokeContract(); ok {
				contract, err := call.ContractAddress.String()
				if err != nil {
					continue
				}
				args, argsExpr := scVals(call.Args)
				function := string(call.FunctionName)
				add("contract call",
					fmt.Sprintf("focus.AssertInvokeHostFunctionArgs(t, %s, %q, %q, %s)",
						opExpr, contract, function, argsExpr),
					func(t focus.TB, tx focus.Value) bool {
						return focus.AssertInvokeHostFunctionArgs(t, focus.Operation(t, tx, i), contract, function, args)
					})
			}
			out = append(out, authCandidates(env, op, i, varName)...)
		}
	}
	return append(out, resourceCandidates(env, varName)...)
}

// authCandidates suggests one assertion per authorization on a contract call:
// who authorized what.
func authCandidates(env *xdr.TransactionEnvelope, op xdr.Operation, opIndex int, varName string) []candidate {
	var out []candidate
	for n, entry := range op.Body.InvokeHostFunctionOp.Auth {
		var invoker string
		if entry.Credentials.Type == xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount {
			source := env.SourceAccount()
			if op.SourceAccount != nil {
				source = *op.SourceAccount
			}
			account := source.ToAccountId()
			invoker = account.Address()
		} else if entry.Credentials.Address != nil {
			address, err := entry.Credentials.Address.Address.String()
			if err != nil {
				continue
			}
			invoker = address
		}

		// An authorization to create a contract names no function, so for one
		// only the invoker is pinned.
		call, callExpr := focus.ContractCall{}, "focus.ContractCall{}"
		if fn, ok := entry.RootInvocation.Function.GetContractFn(); ok {
			contract, err := fn.ContractAddress.String()
			if err != nil {
				continue
			}
			args, argsExpr := scVals(fn.Args)
			call = focus.ContractCall{Contract: contract, Function: string(fn.FunctionName), Args: args}
			callExpr = fmt.Sprintf("focus.ContractCall{Contract: %q, Function: %q, Args: %s}",
				call.Contract, call.Function, argsExpr)
		}

		out = append(out, candidate{
			title:   fmt.Sprintf("operation %d authorization %d", opIndex, n),
			snippet: fmt.Sprintf("focus.AssertContractAuthValid(t, %s, %q, %s)", varName, invoker, callExpr),
			check: func(t focus.TB, tx focus.Value) bool {
				return focus.AssertContractAuthValid(t, tx, invoker, call)
			},
		})
	}
	return out
}

// resourceCandidates suggests what a Soroban transaction declares: its
// resource limits, its resource fee and its footprint.
func resourceCandidates(env *xdr.TransactionEnvelope, varName string) []candidate {
	if env.V1 == nil || env.V1.Tx.Ext.SorobanData == nil {
		return nil
	}
	data := env.V1.Tx.Ext.SorobanData

	instructions := uint32(data.Resources.Instructions)
	read, write := uint32(data.Resources.DiskReadBytes), uint32(data.Resources.WriteBytes)
	fee := int64(data.ResourceFee)
	out := []candidate{
		{
			title: "Soroban resources",
			snippet: fmt.Sprintf("focus.AssertSorobanResources(t, %s, %d, %d, %d)",
				varName, instructions, read, write),
			check: func(t focus.TB, tx focus.Value) bool {
				return focus.AssertSorobanResources(t, tx, instructions, read, write)
			},
		},
		{
			title:   "resource fee",
			snippet: fmt.Sprintf("focus.AssertResourceFee(t, %s, %d)", varName, fee),
			check: func(t focus.TB, tx focus.Value) bool {
				return focus.AssertResourceFee(t, tx, fee)
			},
		},
	}

	readOnly, roErr := footprintKeys(data.Resources.Footprint.ReadOnly)
	readWrite, rwErr := footprintKeys(data.Resources.Footprint.ReadWrite)
	if roErr != nil || rwErr != nil {
		return out
	}
	return append(out, candidate{
		title: "footprint",
		snippet: fmt.Sprintf("focus.AssertFootprintExact(t, %s, %s, %s)",
			varName, stringsExpr(readOnly), stringsExpr(readWrite)),
		check: func(t focus.TB, tx focus.Value) bool {
			return focus.AssertFootprintExact(t, tx, readOnly, readWrite)
		},
	})
}

func footprintKeys(keys []xdr.LedgerKey) ([]string, error) {
	var out []string
	for _, key := range keys {
		encoded, err := focus.FootprintKey(key)
		if err != nil {
			return nil, err
		}
		out = append(out, encoded)
	}
	return out, nil
}

// resultCandidates suggests the outcome of the transaction and of each of its
// operations.
func resultCandidates(s *lens.Summary) []candidate {
	var out []candidate
	add := func(title, snippet string, check func(focus.TB, focus.Value) bool) {
		out = append(out, candidate{title: title, snippet: snippet, input: inputResult, check: check})
	}

	if s.Outcome != nil {
		if s.Outcome.Success {
			add("success", fmt.Sprintf("focus.AssertSucceeded(t, %s)", resultVar), focus.AssertSucceeded)
		} else {
			code := s.Outcome.Reason.Code
			add("result code",
				fmt.Sprintf("focus.AssertResultCode(t, %s, %q)", resultVar, code),
				func(t focus.TB, result focus.Value) bool {
					return focus.AssertResultCode(t, result, code)
				})
		}
	}
	for _, op := range s.Operations {
		if op.Result == nil {
			continue
		}
		index, code := op.Index, op.Result.Code
		add(fmt.Sprintf("operation %d result code", index),
			fmt.Sprintf("focus.AssertOperationResultCode(t, %s, %d, %q)", resultVar, index, code),
			func(t focus.TB, result focus.Value) bool {
				return focus.AssertOperationResultCode(t, result, index, code)
			})
	}
	return out
}

// metaCandidates suggests what the transaction did: the events it emitted, the
// value it returned and the balances it moved.
func metaCandidates(meta *lens.Value) []candidate {
	var out []candidate
	add := func(title, snippet string, check func(focus.TB, focus.Value) bool) {
		out = append(out, candidate{title: title, snippet: snippet, input: inputMeta, check: check})
	}

	// Reading fails for a meta that has no such section, which is an ordinary
	// classic transaction and simply leaves nothing to suggest.
	var events []focus.Event
	if err := focus.Check(func(t focus.TB) bool {
		events = focus.Events(t, meta)
		return true
	}); err != nil {
		events = nil
	}
	if len(events) > 0 {
		count := len(events)
		add("event count",
			fmt.Sprintf("focus.AssertEventCount(t, %s, %d)", metaVar, count),
			func(t focus.TB, meta focus.Value) bool { return focus.AssertEventCount(t, meta, count) })
	}
	seen := make(map[string]bool)
	for i, event := range events {
		data, ok := event.Data.(xdr.ScVal)
		if !ok {
			continue
		}
		topics := make([]xdr.ScVal, 0, len(event.Topics))
		for _, topic := range event.Topics {
			if v, ok := topic.(xdr.ScVal); ok {
				topics = append(topics, v)
			}
		}
		if len(topics) != len(event.Topics) {
			continue
		}

		want := focus.Event{ContractID: event.ContractID, Data: data}
		topicArgs, topicsExpr := scVals(topics)
		want.Topics = topicArgs
		var contractExpr string
		if want.ContractID != "" {
			contractExpr = fmt.Sprintf("ContractID: %q, ", want.ContractID)
		}
		snippet := fmt.Sprintf("focus.AssertEventEmitted(t, %s, focus.Event{%sTopics: %s, Data: %s})",
			metaVar, contractExpr, topicsExpr, scValExpr(data))
		// The assertion matches an event anywhere in the meta, so repeating
		// it for an identical event would check nothing more.
		if seen[snippet] {
			continue
		}
		seen[snippet] = true
		add(fmt.Sprintf("event %d", i), snippet,
			func(t focus.TB, meta focus.Value) bool { return focus.AssertEventEmitted(t, meta, want) })
	}

	if raw, ok := meta.Raw.(*xdr.TransactionMeta); ok {
		if returned := returnValueOf(raw); returned != nil {
			want := *returned
			add("return value",
				fmt.Sprintf("focus.AssertReturnValue(t, %s, %s)", metaVar, scValExpr(want)),
				func(t focus.TB, meta focus.Value) bool { return focus.AssertReturnValue(t, meta, want) })
		}
	}

	var balances []focus.BalanceChange
	if err := focus.Check(func(t focus.TB) bool {
		balances = focus.BalanceChanges(t, meta)
		return true
	}); err != nil {
		balances = nil
	}
	for _, b := range balances {
		add(fmt.Sprintf("balance of %s in %s", abbreviate(b.Account), abbreviateAsset(b.Asset)),
			fmt.Sprintf("focus.AssertBalanceChanged(t, %s, %q, %q, %d)", metaVar, b.Account, b.Asset, b.Delta),
			func(t focus.TB, meta focus.Value) bool {
				return focus.AssertBalanceChanged(t, meta, b.Account, b.Asset, b.Delta)
			})
	}
	return out
}

// returnValueOf reads the value a contract call returned, or nil when the meta
// records none.
func returnValueOf(m *xdr.TransactionMeta) *xdr.ScVal {
	switch {
	case m.V3 != nil && m.V3.SorobanMeta != nil:
		return &m.V3.SorobanMeta.ReturnValue
	case m.V4 != nil && m.V4.SorobanMeta != nil:
		return m.V4.SorobanMeta.ReturnValue
	}
	return nil
}

// scVals pairs a list of Soroban values with the []any literal that spells it.
func scVals(values []xdr.ScVal) ([]any, string) {
	args := make([]any, 0, len(values))
	exprs := make([]string, 0, len(values))
	for _, v := range values {
		args = append(args, v)
		exprs = append(exprs, scValExpr(v))
	}
	return args, "[]any{" + strings.Join(exprs, ", ") + "}"
}

// scValExpr spells a Soroban value as a focus.ScVal call.
//
// The readable form is used only when focus.ScVal reads it back as the same
// value. It guesses a string's type, so a symbol that happens to look like
// base64 XDR, say, has to be spelled in full.
func scValExpr(v xdr.ScVal) string {
	var (
		short focus.Value
		expr  string
	)
	switch v.Type {
	case xdr.ScValTypeScvSymbol:
		if v.Sym != nil {
			short, expr = string(*v.Sym), fmt.Sprintf("%q", string(*v.Sym))
		}
	case xdr.ScValTypeScvAddress:
		if v.Address != nil {
			if address, err := v.Address.String(); err == nil {
				short, expr = address, fmt.Sprintf("%q", address)
			}
		}
	case xdr.ScValTypeScvBool:
		if v.B != nil {
			short, expr = *v.B, fmt.Sprintf("%t", *v.B)
		}
	case xdr.ScValTypeScvU32:
		if v.U32 != nil {
			short, expr = uint32(*v.U32), fmt.Sprintf("uint32(%d)", *v.U32)
		}
	case xdr.ScValTypeScvI32:
		if v.I32 != nil {
			short, expr = int32(*v.I32), fmt.Sprintf("int32(%d)", *v.I32)
		}
	case xdr.ScValTypeScvU64:
		if v.U64 != nil {
			short, expr = uint64(*v.U64), fmt.Sprintf("uint64(%d)", *v.U64)
		}
	case xdr.ScValTypeScvI64:
		if v.I64 != nil {
			short, expr = int64(*v.I64), fmt.Sprintf("int64(%d)", *v.I64)
		}
	}

	encoded, err := xdr.MarshalBase64(v)
	if err != nil {
		// Unreachable for a value that came out of a decoder.
		encoded = ""
	}
	if short != nil {
		var back string
		if focus.Check(func(t focus.TB) bool {
			back, err = xdr.MarshalBase64(focus.ScVal(t, short))
			return err == nil
		}) == nil && back == encoded {
			return "focus.ScVal(t, " + expr + ")"
		}
	}
	return fmt.Sprintf("focus.ScVal(t, %q)", encoded)
}

// stringsExpr spells a list of strings, as nil when it is empty.
func stringsExpr(values []string) string {
	if len(values) == 0 {
		return "nil"
	}
	quoted := make([]string, 0, len(values))
	for _, v := range values {
		quoted = append(quoted, fmt.Sprintf("%q", v))
	}
	return "[]string{" + strings.Join(quoted, ", ") + "}"
}

// abbreviate shortens a strkey for a prompt title.
func abbreviate(address string) string {
	if len(address) <= 12 {
		return address
	}
	return address[:5] + "…" + address[len(address)-4:]
}

// abbreviateAsset shortens the issuer of a CODE:ISSUER label.
func abbreviateAsset(asset string) string {
	code, issuer, ok := strings.Cut(asset, ":")
	if !ok {
		return asset
	}
	return code + ":" + abbreviate(issuer)
}
