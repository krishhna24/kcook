package characterize

import (
	"testing"

	"github.com/krishhna24/kcook/internal/index"
)

func TestScopeEdge(t *testing.T) {
	f := loadFixture(t)
	cases := []struct {
		why, from, to string
		kind          index.RefKind
		want          Verdict
		wantTo        string
		wantKind      index.RefKind
	}{
		{"same file", date + ":juliandayFunc", date + ":isDate", index.RefCall, Keep, "", index.RefCall},
		{"header prototype", date + ":isDate", hdr + ":sqlite3_value_type", index.RefCall, Keep, "", index.RefCall},
		{"header macro", date + ":isDate", hdr + ":SQLITE_NULL", index.RefMacro, Keep, "", index.RefMacro},
		{"cross-TU call declared in a header", fn + ":substrFunc", util + ":sqlite3Utf8CharLen", index.RefCall, Keep, "", index.RefCall},
		{"typedef from another TU, header copy exists", date + ":computeJD", ext + ":i64", index.RefType, Rebound, hdr + ":i64", index.RefType},
		{"local Y resolved to another TU's global", date + ":dateFunc", ext + ":Y", index.RefIdent, Drop, "", index.RefIdent},
		{"local N resolved to another TU's global", fn + ":instrFunc", ext + ":N", index.RefIdent, Drop, "", index.RefIdent},
		{"other TU's static, same-file copy exists", date + ":juliandayFunc", ext + ":isDate", index.RefCall, Rebound, date + ":isDate", index.RefCall},
		{"other TU's static, no visible copy", fn + ":hexFunc", ext + ":isDate", index.RefCall, Drop, "", index.RefCall},
		{"other TU's static from ext", ext + ":dateFunc", date + ":computeYMD", index.RefCall, Drop, "", index.RefCall},
	}
	for _, c := range cases {
		t.Run(c.why, func(t *testing.T) {
			e := index.Edge{From: f.id(t, c.from), To: f.id(t, c.to), Kind: c.kind}
			got, v := ScopeEdge(f.ix, e)
			if v == "" {
				t.Fatal("ScopeEdge returned the zero Verdict: implement M2 task 2.3")
			}
			wantTo := e.To
			if c.wantTo != "" {
				wantTo = f.id(t, c.wantTo)
			}
			if v != c.want || got.To != wantTo || got.Kind != c.wantKind || got.From != e.From {
				t.Errorf("ScopeEdge(%s -> %s) = %s -> %s (%s), want %s -> %s (%s)",
					c.from, c.to, v, f.key(got.To), got.Kind, c.want, f.key(wantTo), c.wantKind)
			}
		})
	}
	t.Run("unknown symbols", func(t *testing.T) {
		if _, v := ScopeEdge(f.ix, index.Edge{From: "nope", To: f.id(t, hdr+":i64")}); v != Drop {
			t.Errorf("unknown From: verdict %q, want drop", v)
		}
	})
	t.Run("rebind to a macro", func(t *testing.T) {
		ix := index.NewFromParts(charRoot, nil, []index.Symbol{
			{ID: "caller", Name: "caller", Kind: index.KindFunc, File: "src/a.c"},
			{ID: "wrong", Name: "MAX", Kind: index.KindFunc, File: "ext/b.c", Static: true},
			{ID: "macro", Name: "MAX", Kind: index.KindMacro, File: "src/a.h"},
		}, nil, nil)
		got, v := ScopeEdge(ix, index.Edge{From: "caller", To: "wrong", Kind: index.RefCall})
		if v != Rebound || got.To != "macro" || got.Kind != index.RefMacro {
			t.Errorf("got %s -> %s (%s), want rebound -> macro (macro)", v, got.To, got.Kind)
		}
	})
}
