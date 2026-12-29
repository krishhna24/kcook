package reforacle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func gatedOracle(t *testing.T) (*Oracle, string) {
	t.Helper()
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	o, err := LocalOracle(root)
	if _, missing := errors.AsType[*MissingToolError](err); missing {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return o, root
}

func TestMeasureMasked(t *testing.T) {
	o, root := gatedOracle(t)
	r, err := MeasureSuite(context.Background(), o, filepath.Join(root, "testdata", "bench", "masked.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + r.Markdown())
	if os.Getenv("KCOOK_REFORACLE_UPDATE") == "1" {
		if err := r.WriteFiles(filepath.Join(root, "testdata", "reforacle")); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range r.Problems() {
		t.Error(p)
	}
}

func TestCompareSmoke(t *testing.T) {
	o, _ := gatedOracle(t)
	ctx := context.Background()
	for _, c := range []struct {
		fn, sql string
		want    Kind
		allowed bool
	}{
		{"abs", "SELECT abs(-5)", Agree, false},
		{"round", "SELECT round(42)", Agree, false},
		{"upper", "SELECT upper('é')", Disagree, true},
		{"timediff", "SELECT timediff('2024-03-01', '2024-02-28')", NotComparable, false},
		{"json_object", `SELECT json_object('b', 1, 'a', 2)`, Agree, false},
		{"replace", "SELECT replace('abc', 'b', 'x')", Agree, false},
	} {
		v := o.Compare(ctx, c.fn, c.sql)
		if v.Kind != c.want || (v.Allowed != nil) != c.allowed {
			t.Errorf("%s: got %s (allowed=%v) %s %s, want %s (allowed=%v)", c.sql, v.Kind, v.Allowed != nil, v.Details, v.Reason, c.want, c.allowed)
		}
	}
}

func TestDetectsWrongSQLite(t *testing.T) {
	o, _ := gatedOracle(t)
	ctx := context.Background()
	wrong := QuotedRunner(func(ctx context.Context, q string) ([]string, error) {
		switch q {
		case QuoteSQL("SELECT abs(-5)"):
			return []string{"-5"}, nil
		case QuoteSQL("SELECT upper('abc')"):
			return []string{"'abc'"}, nil
		case QuoteSQL("SELECT hex(NULL)"):
			return []string{"'00'"}, nil
		case QuoteSQL("SELECT ln(0)"):
			return []string{"0.0"}, nil
		case QuoteSQL(`SELECT json_group_array(column1) FROM (VALUES (1)) WHERE 0`):
			return []string{"'[null]'"}, nil
		}
		return nil, &SQLError{Engine: "sqlite", Msg: "unexpected statement " + q}
	})
	bad := &Oracle{SQLite: wrong, Ref: o.Ref, Mapping: o.Mapping}
	for fn, sql := range map[string]string{
		"abs": "SELECT abs(-5)", "upper": "SELECT upper('abc')", "hex": "SELECT hex(NULL)",
		"log": "SELECT ln(0)", "json_group_array": `SELECT json_group_array(column1) FROM (VALUES (1)) WHERE 0`,
	} {
		if v := bad.Compare(ctx, fn, sql); !v.Unexplained() {
			t.Errorf("%s: wrong SQLite answer not flagged: %s allowed=%v %s", sql, v.Kind, v.Allowed != nil, v.Details)
		}
	}
}
