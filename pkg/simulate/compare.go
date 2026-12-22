package simulate

import (
	"fmt"
	"math"
)

// Budget sets tolerances for simulation resource comparisons.
// A zero Relative means no relative tolerance; a zero Absolute means no absolute tolerance.
// A regression is reported when current exceeds baseline by more than both tolerances.
type Budget struct {
	Instructions BudgetLimit
	ReadBytes    BudgetLimit
	WriteBytes   BudgetLimit
	MinFee       BudgetLimit
	Footprint    BudgetLimit
}

// BudgetLimit defines an allowed regression for one resource.
type BudgetLimit struct {
	Relative float64 // e.g. 0.10 for +10%
	Absolute int64   // absolute units/stroops/entries
}

// Delta reports one resource comparison.
type Delta struct {
	Name     string  `json:"name"`
	Baseline int64   `json:"baseline"`
	Current  int64   `json:"current"`
	Delta    int64   `json:"delta"`
	Percent  float64 `json:"percent"`
	Status   string  `json:"status"` // ok, regressed, improved
}

// Report is the result of comparing two simulations.
type Report struct {
	Deltas    []Delta `json:"deltas"`
	Regressed bool    `json:"regressed"`
	Improved  bool    `json:"improved"`
}

// Compare compares current simulation against baseline using budget tolerances.
func Compare(baseline, current SimulateResult, budget Budget) Report {
	deltas := []Delta{
		compareOne("instructions", int64(baseline.Instructions), int64(current.Instructions), budget.Instructions),
		compareOne("read_bytes", int64(baseline.ReadBytes), int64(current.ReadBytes), budget.ReadBytes),
		compareOne("write_bytes", int64(baseline.WriteBytes), int64(current.WriteBytes), budget.WriteBytes),
		compareOne("min_resource_fee", baseline.MinResourceFee, current.MinResourceFee, budget.MinFee),
		compareOne("footprint_entries", footprintCount(baseline), footprintCount(current), budget.Footprint),
	}
	r := Report{Deltas: deltas}
	for _, d := range deltas {
		if d.Status == "regressed" {
			r.Regressed = true
		}
		if d.Status == "improved" {
			r.Improved = true
		}
	}
	return r
}

func footprintCount(r SimulateResult) int64 {
	if r.Footprint == nil {
		return 0
	}
	return int64(len(r.Footprint.ReadOnly) + len(r.Footprint.ReadWrite))
}

func compareOne(name string, base, cur int64, limit BudgetLimit) Delta {
	d := Delta{Name: name, Baseline: base, Current: cur, Delta: cur - base}
	if base == 0 {
		if cur > 0 {
			d.Percent = 100
		} else {
			d.Percent = 0
		}
	} else {
		d.Percent = (float64(cur-base) / float64(base)) * 100
	}
	switch {
	case cur > base:
		allowedAbs := limit.Absolute
		allowedRel := int64(math.Ceil(float64(base) * limit.Relative))
		allowed := allowedAbs
		if allowedRel > allowed {
			allowed = allowedRel
		}
		if d.Delta > allowed {
			d.Status = "regressed"
		} else {
			d.Status = "ok"
		}
	case cur < base:
		// improvement beyond tolerance is reported but not failing
		allowedAbs := limit.Absolute
		allowedRel := int64(math.Ceil(float64(base) * limit.Relative))
		allowed := allowedAbs
		if allowedRel > allowed {
			allowed = allowedRel
		}
		if base-cur > allowed {
			d.Status = "improved"
		} else {
			d.Status = "ok"
		}
	default:
		d.Status = "ok"
	}
	_ = fmt.Sprintf // keep fmt if needed later
	return d
}
