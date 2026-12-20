package focus

import (
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Typed assertions for the two path-payment operations.
//
// Path payments are central to DEX flows, but until now could only be
// checked through generic XDR matching: AssertPayment and its siblings cover
// Payment, CreateAccount and ChangeTrust, leaving a developer to
// re-implement fragile unwrapping of the result union to assert the amounts
// actually delivered and the assets a payment routed through.
//
// AssertPathPaymentStrictSend / AssertPathPaymentStrictReceive check the
// operation's fields (send/dest amounts, destination, assets and path).
// AssertPathPaymentStrictSendResult / AssertPathPaymentStrictReceiveResult
// check the result: the amount actually delivered (strict send) or actually
// sent (strict receive) on success. Failure result codes -- including
// path-payment-specific ones such as "path_payment_strict_receive_too_few_offers" --
// are already covered by the existing AssertOperationFailed and
// AssertResultCode assertions in results.go; there is nothing path-payment
// specific about reporting a failure code, only about reading the success
// amounts, which is what these result assertions add.

// AssertPathPaymentStrictSend checks that the operation at opIndex is a
// strict-send path payment: it sends exactly wantSendAmount of wantSendAsset,
// delivers at least wantDestMin of wantDestAsset to wantDest, and routes
// through wantPath (which may be empty for a direct payment with no
// intermediate assets).
//
// Amounts are in stroops, the unit the protocol stores. Assets are named the
// way the rest of the package names them: "native" (or "XLM") for the native
// one, and "CODE:ISSUER" for a credit asset.
func AssertPathPaymentStrictSend(t TB, envelope Value, opIndex int, wantSendAsset string, wantSendAmount int64, wantDest string, wantDestAsset string, wantDestMin int64, wantPath []string) bool {
	t.Helper()
	const assertion = "AssertPathPaymentStrictSend"

	op, ok := operationAt(t, assertion, envelope, opIndex)
	if !ok {
		return false
	}
	if op.Body.Type != xdr.OperationTypePathPaymentStrictSend || op.Body.PathPaymentStrictSendOp == nil {
		t.Errorf("%s: operation %d is %s, want a strict-send path payment",
			assertion, opIndex, operationTypeName(op.Body.Type))
		return false
	}
	payment := op.Body.PathPaymentStrictSendOp

	if !assertPathPaymentAsset(t, assertion, opIndex, "send asset", payment.SendAsset, wantSendAsset) {
		return false
	}
	if !assertPathPaymentAsset(t, assertion, opIndex, "destination asset", payment.DestAsset, wantDestAsset) {
		return false
	}
	if !assertPathPaymentDestination(t, assertion, opIndex, payment.Destination, wantDest) {
		return false
	}
	if !assertPathPaymentPath(t, assertion, opIndex, payment.Path, wantPath) {
		return false
	}

	sendSpec, err := assetSpecFromAsset(payment.SendAsset)
	if err != nil {
		t.Errorf("%s: operation %d carries a send asset that could not be read: %v", assertion, opIndex, err)
		return false
	}
	if got := int64(payment.SendAmount); got != wantSendAmount {
		t.Errorf("%s: operation %d send amount is %s, want %s",
			assertion, opIndex,
			amountStroops(payment.SendAmount, sendSpec.unit()),
			amountStroops(xdr.Int64(wantSendAmount), sendSpec.unit()))
		return false
	}

	destSpec, err := assetSpecFromAsset(payment.DestAsset)
	if err != nil {
		t.Errorf("%s: operation %d carries a destination asset that could not be read: %v", assertion, opIndex, err)
		return false
	}
	if got := int64(payment.DestMin); got != wantDestMin {
		t.Errorf("%s: operation %d destination minimum is %s, want %s",
			assertion, opIndex,
			amountStroops(payment.DestMin, destSpec.unit()),
			amountStroops(xdr.Int64(wantDestMin), destSpec.unit()))
		return false
	}
	return true
}

// AssertPathPaymentStrictReceive checks that the operation at opIndex is a
// strict-receive path payment: it sends at most wantSendMax of
// wantSendAsset, delivers exactly wantDestAmount of wantDestAsset to
// wantDest, and routes through wantPath (which may be empty for a direct
// payment with no intermediate assets).
func AssertPathPaymentStrictReceive(t TB, envelope Value, opIndex int, wantSendAsset string, wantSendMax int64, wantDest string, wantDestAsset string, wantDestAmount int64, wantPath []string) bool {
	t.Helper()
	const assertion = "AssertPathPaymentStrictReceive"

	op, ok := operationAt(t, assertion, envelope, opIndex)
	if !ok {
		return false
	}
	if op.Body.Type != xdr.OperationTypePathPaymentStrictReceive || op.Body.PathPaymentStrictReceiveOp == nil {
		t.Errorf("%s: operation %d is %s, want a strict-receive path payment",
			assertion, opIndex, operationTypeName(op.Body.Type))
		return false
	}
	payment := op.Body.PathPaymentStrictReceiveOp

	if !assertPathPaymentAsset(t, assertion, opIndex, "send asset", payment.SendAsset, wantSendAsset) {
		return false
	}
	if !assertPathPaymentAsset(t, assertion, opIndex, "destination asset", payment.DestAsset, wantDestAsset) {
		return false
	}
	if !assertPathPaymentDestination(t, assertion, opIndex, payment.Destination, wantDest) {
		return false
	}
	if !assertPathPaymentPath(t, assertion, opIndex, payment.Path, wantPath) {
		return false
	}

	sendSpec, err := assetSpecFromAsset(payment.SendAsset)
	if err != nil {
		t.Errorf("%s: operation %d carries a send asset that could not be read: %v", assertion, opIndex, err)
		return false
	}
	if got := int64(payment.SendMax); got != wantSendMax {
		t.Errorf("%s: operation %d send maximum is %s, want %s",
			assertion, opIndex,
			amountStroops(payment.SendMax, sendSpec.unit()),
			amountStroops(xdr.Int64(wantSendMax), sendSpec.unit()))
		return false
	}

	destSpec, err := assetSpecFromAsset(payment.DestAsset)
	if err != nil {
		t.Errorf("%s: operation %d carries a destination asset that could not be read: %v", assertion, opIndex, err)
		return false
	}
	if got := int64(payment.DestAmount); got != wantDestAmount {
		t.Errorf("%s: operation %d destination amount is %s, want %s",
			assertion, opIndex,
			amountStroops(payment.DestAmount, destSpec.unit()),
			amountStroops(xdr.Int64(wantDestAmount), destSpec.unit()))
		return false
	}
	return true
}

// AssertPathPaymentStrictSendResult checks that operation opIndex's result
// is a successful strict-send path payment that delivered exactly
// wantDestAmount, the amount the destination actually received.
//
// Use AssertOperationFailed or AssertResultCode to check a failure result
// code; this only reads the delivered amount on success.
func AssertPathPaymentStrictSendResult(t TB, result Value, opIndex int, wantDestAmount int64) bool {
	t.Helper()
	const assertion = "AssertPathPaymentStrictSendResult"

	res, ok := transactionResultFrom(t, assertion, result)
	if !ok {
		return false
	}
	opResult, ok := operationResultAt(t, assertion, res, opIndex)
	if !ok {
		return false
	}

	var (
		success *xdr.PathPaymentStrictSendResultSuccess
		code    xdr.PathPaymentStrictSendResultCode
	)
	if !guard(t, assertion, func() {
		if opResult.Code != xdr.OperationResultCodeOpInner || opResult.Tr == nil {
			return
		}
		tr := opResult.Tr
		if tr.Type != xdr.OperationTypePathPaymentStrictSend || tr.PathPaymentStrictSendResult == nil {
			return
		}
		code = tr.PathPaymentStrictSendResult.Code
		success = tr.PathPaymentStrictSendResult.Success
	}) {
		return false
	}
	if success == nil {
		t.Errorf("%s: operation %d did not succeed as a strict-send path payment (code %s); "+
			"use AssertOperationFailed or AssertResultCode to check a failure code",
			assertion, opIndex, code)
		return false
	}

	destSpec, err := assetSpecFromAsset(success.Last.Asset)
	if err != nil {
		t.Errorf("%s: operation %d delivered an asset that could not be read: %v", assertion, opIndex, err)
		return false
	}
	if got := int64(success.Last.Amount); got != wantDestAmount {
		t.Errorf("%s: operation %d delivered %s, want %s",
			assertion, opIndex,
			amountStroops(success.Last.Amount, destSpec.unit()),
			amountStroops(xdr.Int64(wantDestAmount), destSpec.unit()))
		return false
	}
	return true
}

// AssertPathPaymentStrictReceiveResult checks that operation opIndex's
// result is a successful strict-receive path payment that actually sent
// exactly wantSendAmount -- the strict-receive counterpart of
// AssertPathPaymentStrictSendResult, reading how much the source actually
// paid rather than how much the destination actually received, since a
// strict-receive payment pins the destination amount on the operation
// itself.
//
// Use AssertOperationFailed or AssertResultCode to check a failure result
// code; this only reads the actual send amount on success.
func AssertPathPaymentStrictReceiveResult(t TB, result Value, opIndex int, wantSendAmount int64) bool {
	t.Helper()
	const assertion = "AssertPathPaymentStrictReceiveResult"

	res, ok := transactionResultFrom(t, assertion, result)
	if !ok {
		return false
	}
	opResult, ok := operationResultAt(t, assertion, res, opIndex)
	if !ok {
		return false
	}

	var (
		success *xdr.PathPaymentStrictReceiveResultSuccess
		code    xdr.PathPaymentStrictReceiveResultCode
	)
	if !guard(t, assertion, func() {
		if opResult.Code != xdr.OperationResultCodeOpInner || opResult.Tr == nil {
			return
		}
		tr := opResult.Tr
		if tr.Type != xdr.OperationTypePathPaymentStrictReceive || tr.PathPaymentStrictReceiveResult == nil {
			return
		}
		code = tr.PathPaymentStrictReceiveResult.Code
		success = tr.PathPaymentStrictReceiveResult.Success
	}) {
		return false
	}
	if success == nil {
		t.Errorf("%s: operation %d did not succeed as a strict-receive path payment (code %s); "+
			"use AssertOperationFailed or AssertResultCode to check a failure code",
			assertion, opIndex, code)
		return false
	}

	sentSpec, err := assetSpecFromAsset(success.Last.Asset)
	if err != nil {
		t.Errorf("%s: operation %d sent an asset that could not be read: %v", assertion, opIndex, err)
		return false
	}
	if got := int64(success.Last.Amount); got != wantSendAmount {
		t.Errorf("%s: operation %d sent %s, want %s",
			assertion, opIndex,
			amountStroops(success.Last.Amount, sentSpec.unit()),
			amountStroops(xdr.Int64(wantSendAmount), sentSpec.unit()))
		return false
	}
	return true
}

// assertPathPaymentAsset checks one asset field of a path-payment operation
// against its wanted string form.
func assertPathPaymentAsset(t TB, assertion string, opIndex int, label string, got xdr.Asset, want string) bool {
	t.Helper()

	wantSpec, ok := resolveAssetSpec(t, assertion, label, want)
	if !ok {
		return false
	}
	gotSpec, err := assetSpecFromAsset(got)
	if err != nil {
		t.Errorf("%s: operation %d carries a %s that could not be read: %v", assertion, opIndex, label, err)
		return false
	}
	if gotSpec.id != wantSpec.id {
		t.Errorf("%s: operation %d %s is %s, want %s", assertion, opIndex, label, gotSpec.id, wantSpec.id)
		return false
	}
	return true
}

// assertPathPaymentDestination checks a path payment's destination against
// its wanted strkey address, reducing a muxed account to the account
// underneath it exactly as AssertPayment does.
func assertPathPaymentDestination(t TB, assertion string, opIndex int, got xdr.MuxedAccount, wantDest string) bool {
	t.Helper()

	dest, ok := muxedAddress(t, assertion, got)
	if !ok {
		return false
	}
	want, err := addressFromString(wantDest)
	if err != nil {
		t.Errorf("%s: destination could not be read: %v", assertion, err)
		return false
	}
	if dest != want {
		t.Errorf("%s: operation %d destination is %s, want %s",
			assertion, opIndex, shorten(dest), shorten(want))
		return false
	}
	return true
}

// assertPathPaymentPath checks a path payment's intermediate asset path,
// in order; an empty wantPath asserts a direct payment with no hops.
func assertPathPaymentPath(t TB, assertion string, opIndex int, got []xdr.Asset, wantPath []string) bool {
	t.Helper()

	gotIDs := make([]string, 0, len(got))
	for i, asset := range got {
		spec, err := assetSpecFromAsset(asset)
		if err != nil {
			t.Errorf("%s: operation %d carries a path asset at index %d that could not be read: %v",
				assertion, opIndex, i, err)
			return false
		}
		gotIDs = append(gotIDs, spec.id)
	}

	wantIDs := make([]string, 0, len(wantPath))
	for i, asset := range wantPath {
		spec, ok := resolveAssetSpec(t, assertion, fmt.Sprintf("path asset %d", i), asset)
		if !ok {
			return false
		}
		wantIDs = append(wantIDs, spec.id)
	}

	if equalStrings(gotIDs, wantIDs) {
		return true
	}
	t.Errorf("%s: operation %d path is [%s], want [%s]",
		assertion, opIndex, strings.Join(gotIDs, ", "), strings.Join(wantIDs, ", "))
	return false
}

// transactionResultFrom coerces a transaction result and returns the decoded
// XDR, the result-side counterpart of envelopeFrom.
func transactionResultFrom(t TB, assertion string, v Value) (*xdr.TransactionResult, bool) {
	t.Helper()

	switch val := v.(type) {
	case xdr.TransactionResult:
		return &val, true
	case *xdr.TransactionResult:
		if val == nil {
			t.Errorf("%s: value could not be read: value is a nil *xdr.TransactionResult", assertion)
			return nil, false
		}
		return val, true
	}

	decoded, ok := resolve(t, assertion, "result", v, "TransactionResult")
	if !ok {
		return nil, false
	}
	res, ok := decoded.Raw.(*xdr.TransactionResult)
	if !ok {
		t.Errorf("%s: value is a %s, want a TransactionResult", assertion, decoded.Type)
		return nil, false
	}
	return res, true
}

// operationResultAt locates the operation result at index within res.
func operationResultAt(t TB, assertion string, res *xdr.TransactionResult, index int) (xdr.OperationResult, bool) {
	t.Helper()

	var (
		results []xdr.OperationResult
		ok      bool
	)
	if !guard(t, assertion, func() {
		if res.Result.Results == nil {
			return
		}
		results = *res.Result.Results
		ok = true
	}) {
		return xdr.OperationResult{}, false
	}
	if !ok || index < 0 || index >= len(results) {
		t.Errorf("%s: no operation result at index %d; the result covers %d operation(s)",
			assertion, index, len(results))
		return xdr.OperationResult{}, false
	}
	return results[index], true
}
