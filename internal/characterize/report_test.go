package characterize

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/index"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join(charRoot, "golden", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		gl, wl := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
		for i := 0; i < len(gl) || i < len(wl); i++ {
			var g, w string
			if i < len(gl) {
				g = gl[i]
			}
			if i < len(wl) {
				w = wl[i]
			}
			if g != w {
				t.Fatalf("%s differs at line %d:\n got %q\nwant %q\n(full output below; -update rewrites)\n%s", name, i+1, g, w, got)
			}
		}
	}
}

func handReport(t *testing.T, f *fixture) *Report {
	req := loadTaskReq(t, "instr")
	rel := relatedFor(t, f, map[string]int{"substr": 6, "hex": 5}, "substr", "hex")
	rel[0].Aliases = []string{"substring"}
	rel[0].NArgs = []int{2, 3}
	rel[0].Reasons = []Reason{ReasonSameMacro, ReasonSameTable, ReasonSameCategory, ReasonSameNArg}
	rel[1].Reasons = []Reason{ReasonSameMacro, ReasonSameTable, ReasonSameCategory}
	rel[1].Missing = []string{"xFinal"}
	mk := func(key string, dist int, used ...string) ContextItem {
		s := f.sym(t, key)
		decl := s.Signature + ";"
		if s.Kind != index.KindFunc {
			decl, _ = SymbolText(f.src, s)
		}
		return ContextItem{
			Symbol: s, Dist: dist, UsedBy: used, Decl: decl, Tokens: EstimateTokens(decl),
			Score: float64(len(used)) / float64(dist),
		}
	}
	kept := []ContextItem{mk(hdr+":sqlite3_value_bytes", 1, "hex", "substr"), mk(hdr+":SQLITE_BLOB", 1, "substr")}
	kept[1].Body = "#define SQLITE_BLOB 4"
	cut := []ContextItem{mk(util+":sqlite3Utf8CharLen", 1, "substr")}
	rep := &Report{
		Request: req,
		Related: rel,
		Context: ContextBundle{
			Items:       kept,
			Cut:         cut,
			Scoped:      []ScopeNote{{FromName: "instrFunc", FromFile: fn, ToName: "N", ToFile: ext, Verdict: Drop}},
			TargetFiles: []TargetFile{{Path: fn, Tables: []string{"aBuiltinFunc"}, Score: 11}},
			Guards:      Guards{Callback: []string{"SQLITE_ENABLE_X"}},
			Tokens:      kept[0].Tokens + kept[1].Tokens,
			Budget:      Budget{MaxTokens: 20},
		},
		Templates: []Template{{Lines: []string{Hole, "UNUSED_PARAMETER ( _ ) ;", "if ( _ | _ ) return ;"}, Support: []string{"hexFunc", "lengthFunc"}, ContentLines: 2}},
	}
	r := ContextRecall(rep.Context, []index.SymbolID{f.id(t, hdr+":sqlite3_value_bytes"), f.id(t, hdr+":sqlite3_value_dup")})
	rep.Recall = &r
	rep.AttachNames(f.ix)
	return rep
}

func TestReportMarkdown(t *testing.T) {
	f := loadFixture(t)
	var buf bytes.Buffer
	if err := WriteMarkdown(&buf, handReport(t, f)); err != nil {
		t.Fatal(err)
	}
	golden(t, "report_handbuilt.md", buf.Bytes())
}

func TestReportMarkdownEmpty(t *testing.T) {
	var buf bytes.Buffer
	rep := &Report{Request: loadTaskReq(t, "yearweek")}
	if err := WriteMarkdown(&buf, rep); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Related functions (0)", "None found.", "No candidate files.", "Registration guards: none", "## Templates (0)"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("empty report lacks %q:\n%s", want, buf.String())
		}
	}
	if strings.Contains(buf.String(), "Context recall") {
		t.Error("no mask: no recall section")
	}
}

func TestReportJSONRoundTrip(t *testing.T) {
	f := loadFixture(t)
	rep := handReport(t, f)
	var buf bytes.Buffer
	if err := WriteJSON(&buf, rep); err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	back.names = rep.names
	if !reflect.DeepEqual(&back, rep) {
		t.Errorf("JSON round trip changed the report:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), `"null": true`) {
		t.Error("NULL examples should serialize as \"null\": true")
	}
}
