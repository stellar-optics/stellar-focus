package simulate

import (
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func fp(ro, rw int) *xdr.LedgerFootprint {
	f := &xdr.LedgerFootprint{}
	f.ReadOnly = make([]xdr.LedgerKey, ro)
	f.ReadWrite = make([]xdr.LedgerKey, rw)
	return f
}

func TestCompareDetectsRegression(t *testing.T) {
	base := SimulateResult{Instructions: 100, ReadBytes: 100, WriteBytes: 100, MinResourceFee: 100, Footprint: fp(1, 1)}
	cur := SimulateResult{Instructions: 130, ReadBytes: 100, WriteBytes: 100, MinResourceFee: 100, Footprint: fp(1, 1)}
	r := Compare(base, cur, Budget{Instructions: BudgetLimit{Relative: 0.10}})
	if !r.Regressed {
		t.Fatalf("expected regression: %+v", r)
	}
	if r.Deltas[0].Status != "regressed" {
		t.Fatalf("instructions delta: %+v", r.Deltas[0])
	}
}

func TestCompareImprovementDoesNotFail(t *testing.T) {
	base := SimulateResult{Instructions: 100, ReadBytes: 100, WriteBytes: 100, MinResourceFee: 100}
	cur := SimulateResult{Instructions: 50, ReadBytes: 100, WriteBytes: 100, MinResourceFee: 100}
	r := Compare(base, cur, Budget{Instructions: BudgetLimit{Relative: 0.10}})
	if r.Regressed {
		t.Fatalf("improvement should not regress: %+v", r)
	}
	if !r.Improved {
		t.Fatalf("expected improved flag: %+v", r)
	}
}
