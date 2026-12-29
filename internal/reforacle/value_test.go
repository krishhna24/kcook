package reforacle

import (
	"math"
	"math/big"
	"testing"
)

func IntValue(i int64) Value    { return Value{Class: Integer, I: big.NewInt(i)} }
func RealValue(f float64) Value { return Value{Class: Real, F: f} }
func TextValue(s string) Value  { return Value{Class: Text, S: s} }
func BlobValue(b []byte) Value  { return Value{Class: Blob, B: b} }
func NullValue() Value          { return Value{Class: Null} }

func TestParseQuoted(t *testing.T) {
	for _, c := range []struct {
		in    string
		class Class
		want  string
	}{
		{"NULL", Null, "NULL"},
		{"42", Integer, "42"},
		{"-9223372036854775808", Integer, "-9223372036854775808"},
		{"2.5", Real, "2.5"},
		{"9.2233720368547758e+18", Real, "9.2233720368547758e+18"},
		{"'it''s'", Text, "'it''s'"},
		{"''", Text, "''"},
		{"X'00FF'", Blob, "X'00FF'"},
	} {
		v, err := ParseQuoted(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if v.Class != c.class || v.String() != c.want {
			t.Errorf("%s: got %s %s, want %s %s", c.in, v.Class, v.String(), c.class, c.want)
		}
	}
	if v, _ := ParseQuoted("'it''s'"); v.S != "it's" {
		t.Errorf("text not unescaped: %q", v.S)
	}
	if v, err := ParseQuoted("9.0e+999"); err != nil || !math.IsInf(v.F, 1) {
		t.Errorf("9.0e+999: %v %v", v, err)
	}
	if _, err := ParseQuoted("garbage"); err == nil {
		t.Error("garbage parsed")
	}
}

func TestEqualValueMode(t *testing.T) {
	big1 := Value{Class: Integer, I: new(big.Int).Lsh(big.NewInt(1), 63)}
	for _, c := range []struct {
		name string
		a, b Value
		want bool
		note string
	}{
		{"null-null", NullValue(), NullValue(), true, ""},
		{"null-int", NullValue(), IntValue(0), false, ""},
		{"int-int", IntValue(5), IntValue(5), true, ""},
		{"int-int-diff", IntValue(5), IntValue(6), false, ""},
		{"integral real vs int", RealValue(42), IntValue(42), true, "integer/real"},
		{"int vs integral real", IntValue(1), RealValue(1), true, "integer/real"},
		{"non-integral real vs int", RealValue(42.5), IntValue(42), false, ""},
		{"real tolerance", RealValue(0.6), RealValue(0.6000000000000001), true, "float tolerance"},
		{"real beyond tolerance", RealValue(0.6), RealValue(0.6001), false, ""},
		{"nan-nan", RealValue(math.NaN()), RealValue(math.NaN()), true, ""},
		{"inf-inf", RealValue(math.Inf(1)), RealValue(math.Inf(1)), true, ""},
		{"inf-neg", RealValue(math.Inf(1)), RealValue(math.Inf(-1)), false, ""},
		{"null vs nan", NullValue(), RealValue(math.NaN()), false, ""},
		{"2^63 vs real", big1, RealValue(9223372036854775808), true, "integer/real"},
		{"text", TextValue("abc"), TextValue("abc"), true, ""},
		{"text case", TextValue("abc"), TextValue("ABC"), false, ""},
		{"text vs blob same bytes", TextValue("AB"), BlobValue([]byte("AB")), true, "text/blob"},
		{"blob vs blob", BlobValue([]byte{0, 255}), BlobValue([]byte{0, 255}), true, ""},
		{"text vs int", TextValue("5"), IntValue(5), false, ""},
	} {
		ok, note := equalValues(c.a, c.b, ModeValue, 0)
		if ok != c.want || (ok && note != c.note) {
			t.Errorf("%s: got %v %q, want %v %q", c.name, ok, note, c.want, c.note)
		}
	}
}

func TestEqualJSONMode(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b Value
		want bool
	}{
		{"key order ignored", TextValue(`{"a":1,"b":[1,2]}`), TextValue(`{"b":[1,2],"a":1}`), true},
		{"whitespace ignored", TextValue(`{"a":[1,2]}`), TextValue("{ \"a\" : [ 1, 2 ] }"), true},
		{"array order matters", TextValue(`[1,2]`), TextValue(`[2,1]`), false},
		{"number spelling", TextValue(`{"b":1.50}`), TextValue(`{"b":1.5}`), true},
		{"int vs float spelling", TextValue(`[2]`), TextValue(`[2.0]`), true},
		{"duplicates counted", TextValue(`{"a":1,"a":2}`), TextValue(`{"a":2,"a":1}`), true},
		{"duplicate vs single", TextValue(`{"a":1,"a":1}`), TextValue(`{"a":1}`), false},
		{"string escape", TextValue(`"line\nbreak"`), TextValue(`"line\u000abreak"`), true},
		{"value differs", TextValue(`{"a":1}`), TextValue(`{"a":2}`), false},
		{"null vs sql null", TextValue(`null`), NullValue(), false},
		{"sql nulls", NullValue(), NullValue(), true},
		{"number vs json text", RealValue(3.5), TextValue(`3.5`), true},
		{"not json falls back", TextValue(`x`), TextValue(`x`), true},
		{"big ints exact", TextValue(`[9007199254740993]`), TextValue(`[9007199254740992]`), false},
	} {
		if ok, _ := equalValues(c.a, c.b, ModeJSON, 0); ok != c.want {
			t.Errorf("%s: got %v, want %v", c.name, ok, c.want)
		}
	}
}

func TestEqualJSONExtractMode(t *testing.T) {
	for _, c := range []struct {
		name   string
		sqlite Value
		ref    Value
		want   bool
	}{
		{"unwrapped integer", IntValue(2), TextValue("2"), true},
		{"unwrapped string", TextValue("x"), TextValue(`"x"`), true},
		{"container", TextValue("[1,2,3]"), TextValue("[1, 2, 3]"), true},
		{"missing path", NullValue(), NullValue(), true},
		{"json null", NullValue(), TextValue("null"), true},
		{"string vs number", TextValue("2"), TextValue("2"), false},
		{"wrong value", IntValue(2), TextValue("3"), false},
		{"null vs value", NullValue(), TextValue("1"), false},
	} {
		if ok, _ := equalValues(c.sqlite, c.ref, ModeJSONExtract, 0); ok != c.want {
			t.Errorf("%s: got %v, want %v", c.name, ok, c.want)
		}
	}
}

func TestEqualDatetimeMode(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"2024-01-01 00:00:00", "2024-01-01T00:00:00.000", true},
		{"2024-01-01", "2024-01-01 00:00:00", true},
		{"2024-01-01 12:00", "2024-01-01 12:00:00", true},
		{"2024-01-01 00:00:00", "2024-01-02 00:00:00", false},
		{"12:34:56", "12:34:56.000", true},
		{"not a date", "not a date", true},
	} {
		if ok, _ := equalValues(TextValue(c.a), TextValue(c.b), ModeDatetime, 0); ok != c.want {
			t.Errorf("%q vs %q: got %v, want %v", c.a, c.b, ok, c.want)
		}
	}
	if ok, _ := equalValues(TextValue("2024-01-01"), TextValue("2024-01-01 00:00:00"), ModeValue, 0); ok {
		t.Error("value mode should not normalize dates")
	}
}

func TestDuckValue(t *testing.T) {
	s := func(x string) *string { return &x }
	for _, c := range []struct {
		typ, text string
		null      bool
		want      Value
	}{
		{"INTEGER", "5", false, IntValue(5)},
		{"UBIGINT", "3", false, IntValue(3)},
		{"HUGEINT", "9223372036854775808", false, Value{Class: Integer, I: new(big.Int).Lsh(big.NewInt(1), 63)}},
		{"BOOLEAN", "true", false, IntValue(1)},
		{"DOUBLE", "-inf", false, RealValue(math.Inf(-1))},
		{"DECIMAL(2,1)", "2.5", false, RealValue(2.5)},
		{"BLOB", "00FF", false, BlobValue([]byte{0, 255})},
		{"VARCHAR", "abc", false, TextValue("abc")},
		{"JSON", `{"a":1}`, false, TextValue(`{"a":1}`)},
		{"INTEGER", "", true, NullValue()},
	} {
		r := duckRow{t: s(c.typ)}
		if !c.null {
			r.s = s(c.text)
		}
		v, err := duckValue(r)
		if err != nil {
			t.Fatalf("%s %s: %v", c.typ, c.text, err)
		}
		if ok, _ := equalValues(c.want, v, ModeValue, 0); !ok || v.Class != c.want.Class {
			t.Errorf("%s %q: got %s %s, want %s %s", c.typ, c.text, v.Class, v, c.want.Class, c.want)
		}
	}
}
