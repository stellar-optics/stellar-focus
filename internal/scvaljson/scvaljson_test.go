package scvaljson

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

const (
	account  = "GAAZI4TCR3TY5OJHCTJC2A4QSY6CJWJH5IAJTGKIN2ER7LBNVKOCCWN7"
	contract = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"
)

func TestParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in string
		// want is the SDK's own rendering of the value.
		want     string
		wantType xdr.ScValType
	}{
		{`null`, "(void)", xdr.ScValTypeScvVoid},
		{`{"void": null}`, "(void)", xdr.ScValTypeScvVoid},
		{`true`, "true", xdr.ScValTypeScvBool},
		{`{"bool": false}`, "false", xdr.ScValTypeScvBool},
		{`-7`, "-7", xdr.ScValTypeScvI64},
		{`"counter"`, "counter", xdr.ScValTypeScvSymbol},
		{`"two words"`, "two words", xdr.ScValTypeScvString},
		{`"` + account + `"`, account, xdr.ScValTypeScvAddress},
		{`{"symbol": "Balance"}`, "Balance", xdr.ScValTypeScvSymbol},
		{`{"Symbol": "Balance"}`, "Balance", xdr.ScValTypeScvSymbol},
		{`{"string": "Balance"}`, "Balance", xdr.ScValTypeScvString},
		{`{"address": "` + contract + `"}`, contract, xdr.ScValTypeScvAddress},
		{`{"u32": 4294967295}`, "4294967295", xdr.ScValTypeScvU32},
		{`{"i32": -2147483648}`, "-2147483648", xdr.ScValTypeScvI32},
		{`{"u64": "18446744073709551615"}`, "18446744073709551615", xdr.ScValTypeScvU64},
		{`{"i64": -9223372036854775808}`, "-9223372036854775808", xdr.ScValTypeScvI64},
		{`{"u128": 340282366920938463463374607431768211455}`, "340282366920938463463374607431768211455", xdr.ScValTypeScvU128},
		{`{"i128": -1}`, "-1", xdr.ScValTypeScvI128},
		{`{"i128": -18446744073709551617}`, "-18446744073709551617", xdr.ScValTypeScvI128},
		{`{"u256": 18446744073709551616}`, "18446744073709551616", xdr.ScValTypeScvU256},
		{`{"i256": -2}`, "-2", xdr.ScValTypeScvI256},
		{`{"vec": [{"symbol": "Balance"}, {"address": "` + account + `"}]}`,
			"[Balance " + account + "]", xdr.ScValTypeScvVec},
		{`[1, "a"]`, "[1 a]", xdr.ScValTypeScvVec},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			got, err := Parse([]byte(tc.in))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got.Type != tc.wantType {
				t.Errorf("type = %s, want %s", got.Type, tc.wantType)
			}
			if got.String() != tc.want {
				t.Errorf("value = %s, want %s", got.String(), tc.want)
			}
			if _, err := got.MarshalBinary(); err != nil {
				t.Errorf("the value does not encode: %v", err)
			}
		})
	}
}

func TestParseBytesTimesAndMaps(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		`{"bytes": "0xdeadbeef"}`: "\xde\xad\xbe\xef",
		`{"bytes": "deadbeef"}`:   "\xde\xad\xbe\xef",
		`{"bytes": "3q2+7w=="}`:   "\xde\xad\xbe\xef",
	} {
		got, err := Parse([]byte(in))
		if err != nil {
			t.Fatalf("Parse(%s): %v", in, err)
		}
		if raw, ok := got.GetBytes(); !ok || string(raw) != want {
			t.Errorf("Parse(%s) = %x, want %x", in, raw, want)
		}
	}

	got, err := Parse([]byte(`{"timepoint": 5}`))
	if v, ok := got.GetTimepoint(); err != nil || !ok || v != 5 {
		t.Errorf("timepoint = %v, %v", v, err)
	}
	got, err = Parse([]byte(`{"duration": 6}`))
	if v, ok := got.GetDuration(); err != nil || !ok || v != 6 {
		t.Errorf("duration = %v, %v", v, err)
	}

	// Both map forms build the same value, with an object's keys sorted.
	object, err := Parse([]byte(`{"map": {"b": 2, "a": 1}}`))
	if err != nil {
		t.Fatalf("object map: %v", err)
	}
	entries, err := Parse([]byte(`{"map": [{"key": "a", "val": 1}, {"key": "b", "val": 2}]}`))
	if err != nil {
		t.Fatalf("entry map: %v", err)
	}
	if !object.Equals(entries) {
		t.Errorf("object form %s differs from entry form %s", object.String(), entries.String())
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()

	tests := []struct{ in, want string }{
		{``, "as JSON"},
		{`{"symbol": "a"} x`, "as JSON"},
		{`{"symbol": "a"} {"symbol": "b"}`, "after the first value"},
		{`{"symbol": "has space"}`, "not a symbol"},
		{`{"symbol": "` + strings.Repeat("a", 33) + `"}`, "not a symbol"},
		{`{"symbol": 1}`, "want a string"},
		{`{"address": "GBAD"}`, "not a strkey"},
		{`{"u32": 4294967296}`, "out of range"},
		{`{"u64": -1}`, "out of range"},
		{`{"i128": 170141183460469231731687303715884105728}`, "out of range"},
		{`{"u32": 1.5}`, "not a decimal integer"},
		{`{"u32": true}`, "want an integer"},
		{`1.5`, "not a decimal integer"},
		{`{"bool": 1}`, "want true or false"},
		{`{"bytes": "zz!"}`, "neither hex nor base64"},
		{`{"vec": 1}`, "want an array"},
		{`{"vec": [{"u32": -1}]}`, "element 0"},
		{`{"map": 1}`, "want an object"},
		{`{"map": {"bad key": 1}}`, "not a symbol"},
		{`{"map": {"a": {"u32": -1}}}`, `entry "a"`},
		{`{"map": [{"key": 1}]}`, "entry 0"},
		{`{"map": [{"key": {"u32": -1}, "val": 1}]}`, "entry 0 key"},
		{`{"map": [{"key": 1, "val": {"u32": -1}}]}`, "entry 0 val"},
		{`{"symbl": "a"}`, "unknown value type"},
		{`{"a": 1, "b": 2}`, "exactly one key"},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(tc.in))
			if err == nil {
				t.Fatal("Parse succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
