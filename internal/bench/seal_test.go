package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type fakeFile struct {
	path, content string
}

func writeFake(t *testing.T, root string, files []fakeFile) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(root, f.path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const fakeFuncC = `/*
** Implementation of misc SQL functions.
*/
#include "sqliteInt.h"

/*
** Implementation of frobnicate(X): frobs X.
*/
static void frobFunc(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  i64 iFrobAccum = sqlite3_value_int64(argv[0]);
  if( iFrobAccum<0 ){
    sqlite3_result_error(ctx, "frob overflow", -1);
    return;
  }
  sqlite3_result_int64(ctx, iFrobAccum*2);
}

/* A helper.  Unlike frobnicate() it does nothing. */
static void otherFunc(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  sqlite3_result_int(ctx, 1); /* count(*) is elsewhere */
}

void sqlite3RegisterBuiltinFunctions(void){
  static FuncDef aBuiltinFunc[] = {
    FUNCTION(frobnicate,         1, 0, 0, frobFunc         ),
    FUNCTION(other,              1, 0, 0, otherFunc        ),
  };
}
`

func fakeTree() []fakeFile {
	return []fakeFile{
		{"configure", "#!/bin/sh\necho configured\n"},
		{"main.mk", "TESTSRC = \\\n  $(TOP)/src/test_frob.c \\\n  $(TOP)/ext/misc/frobext.c\n\nSRC = $(TOP)/src/func.c\nFUZZCHECK_SRC += $(TOP)/ext/misc/frobext.c\nEXTRA = $(TOP)/ext/misc/frobext.c \\\n  $(TOP)/src/ext.c\n"},
		{"Makefile.msc", "FUZZCHECK_SRC = $(FUZZCHECK_SRC) $(TOP)\\ext\\misc\\frobext.c\nOTHER = 1\n"},
		{"manifest", "C Add\\sfrobnicate()\nD 2026-01-02T03:04:05.678\nF src/func.c 0123\nP abcdef\n"},
		{"manifest.uuid", "c63252be05c68d554991a6c822b67595ea358916c16f2c27d1c611000e56a985\n"},
		{"manifest.tags", "branch trunk\ntag version-9.9.9\n"},
		{"sqlite3.c", "/* amalgamation */\nstatic void frobFunc(void){}\n"},
		{"README.md", "SQLite.\n"},
		{"libsqlite3.so", "\x7fELF\x02\x01\x01 fake"},
		{"art/logo.gif", "GIF89a\x00\x00frobnicate"},
		{"tool/mksqlite3c.tcl", "foreach file {\n   func.c\n   ext.c\n} {}\n"},
		{"src/func.c", fakeFuncC},
		{"src/ext.c", "/* nothing here */\nint x;\n"},
		{"src/where.c", "/*\n** The frobnicate() optimisation.\n*/\nint w; /* plain */\nconst char *z = \"frobnicate\"; // frobFunc was here\n"},
		{"src/test_frob.c", "/* test-only copy */\nstatic void frobTest(void){ int iFrobAccum = 0; }\n"},
		{"src/test_note.c", "/* see iFrobAccum */\nint note;\n"},
		{"src/shell.c.in", "INCLUDE ../ext/misc/frobext.c\nINCLUDE ../ext/misc/other.c\nINCLUDE ../ext/misc/uses.c\nstatic void init(void){\n    sqlite3_frobext_init(p->db, 0, 0);\n    sqlite3_other_init(p->db, 0, 0);\n    sqlite3_uses_open(p->db);\n    run(\"SELECT frobnicate(1)\");\n}\n"},
		{"ext/misc/uses.c", "int sqlite3_uses_open(sqlite3 *db){\n  return sqlite3_exec(db, \"SELECT 'frobnicate'\", 0, 0, 0);\n}\n"},
		{"ext/misc/frobext.c", "/* An extension. */\nint sqlite3_frobext_init(sqlite3 *db, char **pz, const sqlite3_api_routines *pApi){\n  return sqlite3_create_function(db, \"frobnicate\", 1, 0, 0, xFrob, 0, 0);\n}\n"},
		{"ext/misc/other.c", "/* Unrelated. */\nint sqlite3_other_init(sqlite3 *db, char **pz, const sqlite3_api_routines *pApi){ return 0; }\n"},
		{"doc/frob.md", "# frobnicate\n\nUse frobnicate(X).\n"},
		{"doc/other.md", "# other\n"},
		{"test/frob.test", "do_execsql_test frob-1 { SELECT frobnicate(2) } 4\n"},
		{"test/other.test", "do_execsql_test other-1 { SELECT other(2) } 1\n"},
		{"test/tester.tcl", "proc count_rows {} { db eval {SELECT count(*) FROM t} }\n"},
	}
}

func fakeTask() Task {
	return Task{
		ID: "masked-frobnicate", Kind: KindMasked, SQLName: "frobnicate",
		Mask: &MaskSpec{File: "src/func.c", Callbacks: []string{"frobFunc"}, Registrations: []string{"frobnicate"}},
	}
}

func actionFor(sw *SealedWorkspace, path string) *SealAction {
	for i := range sw.Actions {
		if sw.Actions[i].Path == path {
			return &sw.Actions[i]
		}
	}
	return nil
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSealFakeTree(t *testing.T) {
	src := t.TempDir()
	writeFake(t, src, fakeTree())
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(src, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("func.c", filepath.Join(src, "src", "func-link.c")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "sealed")
	before := snapshotDir(t, src)

	sw, err := Seal(context.Background(), fakeTask(), SealSource{Tree: src, Dest: dest})
	if err != nil {
		t.Fatal(err)
	}
	if after := snapshotDir(t, src); after != before {
		t.Fatal("Seal modified the source tree")
	}

	got := map[string]string{}
	for _, tm := range sw.Terms {
		got[tm.Text] = tm.Kind
	}
	for text, kind := range map[string]string{"frobnicate": TermSQLName, "frobFunc": TermCallback, "iFrobAccum": TermIdentifier, "frob overflow": TermLiteral} {
		if got[text] != kind {
			t.Errorf("term %q: kind %q, want %q (terms %v)", text, got[text], kind, sw.Terms)
		}
	}
	for text := range got {
		if text == "sqlite3_value_int64" || text == "sqlite3_result_error" {
			t.Errorf("common API %s chosen as distinctive", text)
		}
	}

	wantRemoved := []string{
		"doc/frob.md", "escape", "ext/misc/frobext.c", "libsqlite3.so", "sqlite3.c",
		"src/test_frob.c", "test/frob.test",
	}
	if r := sw.Removed(); strings.Join(r, ",") != strings.Join(wantRemoved, ",") {
		t.Errorf("removed\n %v\nwant\n %v", r, wantRemoved)
	}
	for _, f := range wantRemoved {
		if _, err := os.Lstat(filepath.Join(dest, f)); err == nil {
			t.Errorf("%s still exists", f)
		}
		if a := actionFor(sw, f); a == nil || a.Reason == "" {
			t.Errorf("%s: no recorded reason", f)
		}
	}
	for _, f := range []string{"doc/other.md", "test/other.test", "test/tester.tcl", "ext/misc/other.c", "ext/misc/uses.c", "art/logo.gif", "src/func-link.c", "README.md", "src/test_note.c"} {
		if _, err := os.Lstat(filepath.Join(dest, f)); err != nil {
			t.Errorf("%s was removed: %v", f, err)
		}
	}

	if m := readFile(t, filepath.Join(dest, "manifest")); m != "C kcook\\ssealed\\stree\nD 2026-01-02T03:04:05.678\n" {
		t.Errorf("manifest = %q", m)
	}
	if u := readFile(t, filepath.Join(dest, "manifest.uuid")); strings.Trim(u, "0\n") != "" {
		t.Errorf("manifest.uuid = %q", u)
	}
	if tg := readFile(t, filepath.Join(dest, "manifest.tags")); strings.Contains(tg, "version") {
		t.Errorf("manifest.tags = %q", tg)
	}

	fc := readFile(t, filepath.Join(dest, "src/func.c"))
	if strings.Contains(fc, "frob") {
		t.Errorf("func.c still mentions frob:\n%s", fc)
	}
	if !strings.Contains(fc, "otherFunc") || !strings.Contains(fc, "count(*) is elsewhere") {
		t.Errorf("func.c lost unrelated code or comments:\n%s", fc)
	}
	wc := readFile(t, filepath.Join(dest, "src/where.c"))
	if want := "/*\n\n*/\nint w; /* plain */\nconst char *z = \"frobnicate\"; //\n"; wc != want {
		t.Errorf("where.c =\n%q\nwant\n%q", wc, want)
	}
	if a := actionFor(sw, "src/where.c"); a == nil || a.Action != "strip-comments" || fmt.Sprint(a.Lines) != "[1 5]" {
		t.Errorf("where.c action = %+v", a)
	}

	sh := readFile(t, filepath.Join(dest, "src/shell.c.in"))
	if want := "INCLUDE ../ext/misc/other.c\nINCLUDE ../ext/misc/uses.c\nstatic void init(void){\n    sqlite3_other_init(p->db, 0, 0);\n    sqlite3_uses_open(p->db);\n    run(\"SELECT frobnicate(1)\");\n}\n"; sh != want {
		t.Errorf("shell.c.in =\n%s", sh)
	}
	mk := readFile(t, filepath.Join(dest, "main.mk"))
	if want := "TESTSRC =\n\nSRC = $(TOP)/src/func.c\nEXTRA = \\\n  $(TOP)/src/ext.c\n"; mk != want {
		t.Errorf("main.mk =\n%q\nwant\n%q", mk, want)
	}
	if msc := readFile(t, filepath.Join(dest, "Makefile.msc")); msc != "OTHER = 1\n" {
		t.Errorf("Makefile.msc = %q", msc)
	}
	if a := actionFor(sw, "ext/misc/uses.c"); a == nil || a.Action != "keep" || !strings.Contains(a.Reason, "sqlite3_uses_open") {
		t.Errorf("uses.c action = %+v", a)
	}
	if a := actionFor(sw, "src/test_note.c"); a == nil || a.Action != "strip-comments" {
		t.Errorf("test_note.c (comment-only hit) action = %+v", a)
	}

	leaks, err := Audit(sw, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got2 []string
	for _, l := range Unallowed(leaks) {
		got2 = append(got2, fmt.Sprintf("%s:%d:%s", l.Path, l.Line, l.Context))
	}
	if want := "ext/misc/uses.c:2:string src/where.c:5:string"; strings.Join(got2, " ") != want {
		t.Errorf("leaks = %v, want %s", Unallowed(leaks), want)
	}
	var usage int
	for _, l := range leaks {
		if l.Allowed == "sql-call-usage" && l.Path == "src/shell.c.in" {
			usage++
		}
	}
	if usage != 1 {
		t.Errorf("want one allowed usage in shell.c.in: %v", leaks)
	}

	if _, err := json.Marshal(sw); err != nil {
		t.Fatal(err)
	}
}

func TestSealGenericName(t *testing.T) {
	src := t.TempDir()
	writeFake(t, src, []fakeFile{
		{"manifest", "C x\nD 2026-01-02T03:04:05.678\n"},
		{"src/func.c", "/*\n** Implementation of the count() aggregate.\n*/\nstatic void countStep(sqlite3_context *c, int n, sqlite3_value **v){\n  CountCtx *pKcookCnt = sqlite3_aggregate_context(c, 8);\n  pKcookCnt->n++;\n}\nvoid r(void){\n  static FuncDef a[] = {\n    AGGREGATE(count, 1, 0, 0, countStep, 0),\n  };\n}\n"},
		{"src/where.c", "/* count of terms */\nint n;\n/* COUNT(*) optimisation */\nstatic const char *zSql = \"SELECT count(*) FROM x\";\n"},
		{"test/count.test", "SELECT count(*) FROM t\n"},
		{"test/words.test", "# we count the rows by hand\n"},
		{"doc/x.md", "The count of things.\n"},
	})
	tk := Task{
		ID: "masked-count", Kind: KindMasked, SQLName: "count",
		Mask: &MaskSpec{File: "src/func.c", Callbacks: []string{"countStep"}, Registrations: []string{"count"}},
	}
	sw, err := Seal(context.Background(), tk, SealSource{Tree: src, Dest: filepath.Join(t.TempDir(), "s")})
	if err != nil {
		t.Fatal(err)
	}
	if r := strings.Join(sw.Removed(), ","); r != "test/count.test" {
		t.Errorf("removed %s", r)
	}
	wc := readFile(t, filepath.Join(sw.Dir, "src/where.c"))
	if !strings.Contains(wc, "/* count of terms */") || strings.Contains(wc, "COUNT(*) optimisation") || !strings.Contains(wc, `"SELECT count(*) FROM x"`) {
		t.Errorf("where.c =\n%s", wc)
	}
	leaks, err := Audit(sw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if un := Unallowed(leaks); len(un) != 0 {
		t.Errorf("unallowed: %v", un)
	}
	var allowed int
	for _, l := range leaks {
		if l.Allowed == "sql-call-usage" && l.Path == "src/where.c" {
			allowed++
		}
	}
	if allowed != 1 {
		t.Errorf("want 1 allowed usage hit in where.c, got %v", leaks)
	}
}

func TestSealPinned(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	hist := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := snapshotGit(context.Background(), hist, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	git("init", "-q", "-b", "trunk")
	base := strings.Replace(fakeFuncC, "    FUNCTION(frobnicate,         1, 0, 0, frobFunc         ),\n", "", 1)
	if fd, err := FindFunc([]byte(base), "frobFunc"); err == nil {
		base = base[:fd.Doc.Start] + base[fd.Def.End:]
	}
	writeFake(t, hist, []fakeFile{
		{"manifest", "C pin\nD 2025-01-01T00:00:00.000\n"},
		{"src/func.c", base},
		{"ext/misc/frobext.c", "static void xFrob(void){ long iFrobAccum = 0; }\n"},
	})
	git("add", "-A")
	git("commit", "-q", "-m", "pin")
	pin := git("rev-parse", "HEAD")
	writeFake(t, hist, []fakeFile{{"src/func.c", fakeFuncC}})
	git("commit", "-q", "-am", "add frobnicate")
	git("tag", "version-9.9.9")

	tk := fakeTask()
	tk.ID, tk.Kind = "contam-frobnicate", KindContamination
	tk.Pin = &Pin{PinRef: pin, History: &PinHistory{FirstRelease: "version-9.9.9"}}
	before := git("status", "--porcelain")
	sw, err := Seal(context.Background(), tk, SealSource{History: hist, Dest: filepath.Join(t.TempDir(), "s")})
	if err != nil {
		t.Fatal(err)
	}
	if after := git("status", "--porcelain"); after != before {
		t.Fatalf("history clone changed: %q", after)
	}
	if sw.Base != pin || sw.Reference != "version-9.9.9:src/func.c" || sw.Mask != nil {
		t.Errorf("base %s reference %s mask %v", sw.Base, sw.Reference, sw.Mask)
	}
	var hasIdent bool
	for _, tm := range sw.Terms {
		hasIdent = hasIdent || (tm.Text == "iFrobAccum" && tm.Kind == TermIdentifier)
	}
	if !hasIdent {
		t.Errorf("terms %v lack iFrobAccum from the release body", sw.Terms)
	}
	if r := strings.Join(sw.Removed(), ","); r != "ext/misc/frobext.c" {
		t.Errorf("removed %s", r)
	}
	if _, err := os.Stat(filepath.Join(sw.Dir, ".git")); err == nil {
		t.Error(".git in sealed tree")
	}
	leaks, err := Audit(sw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if un := Unallowed(leaks); len(un) != 0 {
		t.Errorf("leaks: %v", un)
	}

	tk.Pin.PinRef = "version-9.9.9"
	if _, err := Seal(context.Background(), tk, SealSource{History: hist, Dest: filepath.Join(t.TempDir(), "s2")}); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Errorf("seal at release: err = %v", err)
	}
}

func TestSealRejects(t *testing.T) {
	src := t.TempDir()
	writeFake(t, src, fakeTree())
	ctx := context.Background()
	if _, err := Seal(ctx, fakeTask(), SealSource{Tree: src, Dest: filepath.Join(src, "inside")}); err == nil {
		t.Error("dest inside the source tree accepted")
	}
	nonEmpty := t.TempDir()
	writeFake(t, nonEmpty, []fakeFile{{"x", "x"}})
	if _, err := Seal(ctx, fakeTask(), SealSource{Tree: src, Dest: nonEmpty}); err == nil {
		t.Error("non-empty dest accepted")
	}
	ct := fakeTask()
	ct.Kind = KindContamination
	ct.Pin = &Pin{PinRef: "abc"}
	if _, err := Seal(ctx, ct, SealSource{Tree: src, Dest: filepath.Join(t.TempDir(), "s")}); err == nil || !strings.Contains(err.Error(), "History") {
		t.Errorf("contamination task without history: %v", err)
	}
}

func snapshotDir(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(&b, "%s %d %v %d\n", rel, fi.Size(), fi.Mode(), fi.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

var sealRealTasks = []string{
	"masked-sign", "masked-json_array_length", "masked-json_group_object", "masked-group_concat",
	"contam-median", "contam-unistr",
}

var knownMaskBreaks = map[string]bool{}

func realEnv(t *testing.T) (srcTree, hist string, byID map[string]Task, ids []string, check func()) {
	t.Helper()
	srcTree, hist = os.Getenv("KCOOK_SQLITE_SRC"), os.Getenv("KCOOK_SQLITE_HISTORY")
	if srcTree == "" || hist == "" {
		t.Skip("KCOOK_SQLITE_SRC and KCOOK_SQLITE_HISTORY not both set")
	}
	suites, err := LoadSuites(filepath.Join("..", "..", "testdata", "bench"))
	if err != nil {
		t.Fatal(err)
	}
	byID = map[string]Task{}
	for _, s := range suites {
		for _, tk := range s.Tasks {
			if tk.Kind != KindMissing {
				byID[tk.ID] = tk
				ids = append(ids, tk.ID)
			}
		}
	}
	status := func(dir string) string {
		out, err := snapshotGit(context.Background(), dir, "status", "--short")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	stBefore, htBefore := status(srcTree), status(hist)
	return srcTree, hist, byID, ids, func() {
		if s := status(srcTree); s != stBefore {
			t.Errorf("KCOOK_SQLITE_SRC status changed: %q", s)
		}
		if s := status(hist); s != htBefore {
			t.Errorf("KCOOK_SQLITE_HISTORY status changed: %q", s)
		}
	}
}

func TestSealAuditAllTasks(t *testing.T) {
	srcTree, hist, byID, ids, check := realEnv(t)
	defer check()
	ctx := context.Background()
	work := t.TempDir()
	start := time.Now()
	for _, id := range ids {
		tk := byID[id]
		sw, err := Seal(ctx, tk, SealSource{Tree: srcTree, History: hist, Dest: filepath.Join(work, id)})
		if knownMaskBreaks[id] {
			if err == nil || !strings.Contains(err.Error(), "unbalanced") {
				t.Errorf("%s: expected the known #endif mask break, got %v (fixed? update knownMaskBreaks)", id, err)
			} else {
				t.Logf("%-28s refused (known mask bug): %v", id, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		leaks, err := Audit(sw, nil)
		if err != nil {
			t.Fatal(err)
		}
		un := Unallowed(leaks)
		t.Logf("%-28s removed %3d (%3d .test)  terms %2d  hits %3d  leaks %d", id, len(sw.Removed()), countTests(sw), len(sw.Terms), len(leaks), len(un))
		for _, l := range un {
			t.Errorf("%s leak: %s", id, l)
		}
		if err := os.RemoveAll(sw.Dir); err != nil {
			t.Error(err)
		}
	}
	t.Logf("%d tasks in %v", len(ids), time.Since(start).Round(time.Millisecond))
}

func TestSealRealTasks(t *testing.T) {
	srcTree, hist, byID, _, check := realEnv(t)
	defer check()
	build := os.Getenv("KCOOK_SEAL_NOBUILD") != "1"
	var bw string
	if build {
		bw = bwrapWorks(t)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	jobs := max(2, runtime.NumCPU())
	work := t.TempDir()
	for _, id := range sealRealTasks {
		tk, ok := byID[id]
		if !ok {
			t.Fatalf("no task %s", id)
		}
		t.Run(id, func(t *testing.T) {
			start := time.Now()
			sw, err := Seal(ctx, tk, SealSource{Tree: srcTree, History: hist, Dest: filepath.Join(work, id, "tree")})
			if err != nil {
				t.Fatal(err)
			}
			sealDur := time.Since(start)
			counts := map[string]int{}
			for _, a := range sw.Actions {
				counts[a.Action]++
			}
			t.Logf("base %.12s ref %s, sealed in %v: %v", sw.Base, sw.Reference, sealDur.Round(time.Millisecond), counts)
			var terms []string
			for _, tm := range sw.Terms {
				terms = append(terms, fmt.Sprintf("%s:%q", tm.Kind, tm.Text))
			}
			t.Logf("terms: %s", strings.Join(terms, " "))
			for _, a := range sw.Actions {
				if a.Action != "remove" || !strings.HasSuffix(a.Path, ".test") {
					t.Logf("  %-14s %s — %s %v", a.Action, a.Path, a.Reason, a.Lines)
				}
			}
			t.Logf("  (+ %d .test files removed)", countTests(sw))

			start = time.Now()
			leaks, err := Audit(sw, nil)
			if err != nil {
				t.Fatal(err)
			}
			un := Unallowed(leaks)
			t.Logf("audit in %v: %d hits, %d allowed, %d leaks", time.Since(start).Round(time.Millisecond), len(leaks), len(leaks)-len(un), len(un))
			for _, l := range un {
				t.Errorf("leak: %s", l)
			}
			if !build {
				return
			}
			before := snapshotDir(t, sw.Dir)
			start = time.Now()
			out, err := BuildSealed(ctx, sw, filepath.Join(work, id, "build"), jobs, Isolation{Bwrap: bw, Deny: DefaultDeny(repoRoot(t))})
			if err != nil {
				t.Fatalf("build failed after %v: %v\n%s", time.Since(start), err, out)
			}
			t.Logf("configure && make sqlite3 in sandbox: ok in %v (%s)", time.Since(start).Round(time.Second), firstLineOf(out))
			if snapshotDir(t, sw.Dir) != before {
				t.Error("the build changed the sealed tree")
			}
			if err := os.RemoveAll(filepath.Join(work, id, "build")); err != nil {
				t.Error(err)
			}
		})
	}
}

func countTests(sw *SealedWorkspace) int {
	n := 0
	for _, a := range sw.Actions {
		if a.Action == "remove" && strings.HasSuffix(a.Path, ".test") {
			n++
		}
	}
	return n
}
