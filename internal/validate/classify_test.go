package validate

import "testing"

func TestClassifyCompilerOutput(t *testing.T) {
	tests := []struct {
		name   string
		out    string
		kind   Kind
		file   string
		line   int
		symbol string
	}{
		{
			"gcc missing semicolon",
			"a.c: In function 'g':\na.c:6:33: error: expected ';' before '}' token\n    6 | int g(void){ int x = y; return x }\n      |                                 ^~",
			KindSyntax, "a.c", 6, "",
		},
		{
			"clang missing semicolon",
			"a.c:6:33: error: expected ';' after return statement\n    6 | int g(void){ int x = y; return x }",
			KindSyntax, "a.c", 6, "",
		},
		{
			"gcc unterminated string",
			"src/func.c:250:10: error: missing terminating \" character",
			KindSyntax, "src/func.c", 250, "",
		},
		{
			"gcc stray char",
			"src/func.c:12:1: error: stray '@' in program",
			KindSyntax, "src/func.c", 12, "",
		},
		{
			"gcc undeclared variable (UTF-8 quotes)",
			"a.c:6:22: error: ‘y’ undeclared (first use in this function)\na.c:6:22: note: each undeclared identifier is reported only once for each function it appears in",
			KindUndeclared, "a.c", 6, "y",
		},
		{
			"clang undeclared variable",
			"a.c:6:22: error: use of undeclared identifier 'y'",
			KindUndeclared, "a.c", 6, "y",
		},
		{
			"gcc AGGREGATE implicit declaration",
			"src/func.c:3547:5: error: implicit declaration of function 'AGGREGATE'; did you mean 'WAGGREGATE'? [-Wimplicit-function-declaration]",
			KindUndeclared, "src/func.c", 3547, "AGGREGATE",
		},
		{
			"clang AGGREGATE implicit declaration",
			"a.c:5:41: error: call to undeclared function 'AGGREGATE'; ISO C99 and later do not support implicit function declarations [-Wimplicit-function-declaration]",
			KindUndeclared, "a.c", 5, "AGGREGATE",
		},
		{
			"gcc undeclared here (not in a function)",
			"aggregate_macro.c:20:13: error: 'kcook_sum' undeclared here (not in a function); did you mean 'KcookSum'?",
			KindUndeclared, "aggregate_macro.c", 20, "kcook_sum",
		},
		{
			"gcc unknown type",
			"src/func.c:240:3: error: unknown type name 'sqlite_int128'",
			KindUndeclared, "src/func.c", 240, "sqlite_int128",
		},
		{
			"gcc no member",
			"src/func.c:260:9: error: 'Mem' has no member named 'zText'",
			KindUndeclared, "src/func.c", 260, "Mem",
		},
		{
			"gcc incompatible callback type",
			"a.c:5:36: error: initialization of 'void (*)(ctx *, int)' from incompatible pointer type 'void (*)(ctx *, int,  char **)' [-Wincompatible-pointer-types]\na.c:5:36: note: (near initialization for 'tab[0].x')",
			KindTypeMismatch, "a.c", 5, "",
		},
		{
			"clang incompatible callback type",
			"a.c:5:36: error: incompatible function pointer types initializing 'fn' (aka 'void (*)(struct ctx *, int)') with an expression of type 'void (ctx *, int, char **)' [-Wincompatible-function-pointer-types]",
			KindTypeMismatch, "a.c", 5, "fn",
		},
		{
			"gcc int to pointer",
			"a.c:5:41: error: initialization of 'const char *' from 'int' makes pointer from integer without a cast [-Wint-conversion]",
			KindTypeMismatch, "a.c", 5, "",
		},
		{
			"gcc too few arguments",
			"src/func.c:255:3: error: too few arguments to function 'sqlite3_result_text'",
			KindTypeMismatch, "src/func.c", 255, "sqlite3_result_text",
		},
		{
			"gcc conflicting types",
			"src/func.c:230:13: error: conflicting types for 'instrFunc'; have 'void(sqlite3_context *, int)'",
			KindTypeMismatch, "src/func.c", 230, "instrFunc",
		},
		{
			"gcc redefinition",
			"src/func.c:300:13: error: redefinition of 'instrFunc'\nsrc/func.c:247:13: note: previous definition of 'instrFunc' with type 'void(sqlite3_context *, int,  sqlite3_value **)'",
			KindRedefinition, "src/func.c", 300, "instrFunc",
		},
		{
			"gcc missing header",
			"src/func.c:16:10: fatal error: sqliteInt2.h: No such file or directory\ncompilation terminated.",
			KindCompileError, "src/func.c", 16, "",
		},
		{
			"GNU ld undefined reference",
			"/usr/bin/x86_64-linux-gnu-ld.bfd: /tmp/ccLXi5X7.o: in function `kcookCharatFunc':\nsqlite3.c:(.text+0x1b2e4): undefined reference to `sqlite3KcookUtf8Len'\ncollect2: error: ld returned 1 exit status",
			KindLinkError, "", 0, "sqlite3KcookUtf8Len",
		},
		{
			"lld undefined symbol",
			"ld.lld: error: undefined symbol: sqlite3KcookUtf8Len\n>>> referenced by sqlite3.c\nclang: error: linker command failed with exit code 1 (use -v to see invocation)",
			KindLinkError, "", 0, "sqlite3KcookUtf8Len",
		},
		{
			"GNU ld multiple definition",
			"/usr/bin/ld: shell.o: in function `instrFunc':\nshell.c:(.text+0x10): multiple definition of `instrFunc'; sqlite3.o:sqlite3.c:(.text+0x20): first defined here",
			KindLinkError, "", 0, "instrFunc",
		},
		{
			"macOS ld",
			"Undefined symbols for architecture arm64:\n  \"_sqlite3KcookUtf8Len\", referenced from:\n      _kcookCharatFunc in sqlite3.o\nld: symbol(s) not found for architecture arm64",
			KindLinkError, "", 0, "sqlite3KcookUtf8Len",
		},
		{
			"only a link summary",
			"collect2: error: ld returned 1 exit status",
			KindLinkError, "", 0, "",
		},
		{
			"unclassified error",
			"src/func.c:9:1: error: initializer element is not constant",
			KindCompileError, "src/func.c", 9, "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fails := ParseCompilerOutput(tt.out, "/work/tree")
			if len(fails) == 0 {
				t.Fatalf("no failures parsed from:\n%s", tt.out)
			}
			f := fails[0]
			if f.Kind != tt.kind || f.File != tt.file || f.Line != tt.line || f.Symbol != tt.symbol {
				t.Errorf("got kind=%s file=%q line=%d symbol=%q, want kind=%s file=%q line=%d symbol=%q (msg %q)",
					f.Kind, f.File, f.Line, f.Symbol, tt.kind, tt.file, tt.line, tt.symbol, f.Message)
			}
		})
	}
}

func TestParseCompilerOutputDetails(t *testing.T) {
	out := `/work/tree/src/func.c: In function 'kcookFunc':
/work/tree/src/func.c:6:22: error: 'y' undeclared (first use in this function)
    6 |   int x = y;
      |           ^
/work/tree/src/func.c:6:22: note: each undeclared identifier is reported only once
/work/tree/src/func.c:7:3: warning: unused variable 'q' [-Wunused-variable]
/work/tree/src/func.c:9:1: error: expected ';' before '}' token
make: *** [Makefile:10: sqlite3] Error 1`
	fails := ParseCompilerOutput(out, "/work/tree")
	if len(fails) != 2 {
		t.Fatalf("got %d failures %+v, want 2 (warnings and make's summary are ignored)", len(fails), fails)
	}
	if fails[0].File != "src/func.c" {
		t.Errorf("path not made repo-relative: %q", fails[0].File)
	}
	if want := 4; countLines(fails[0].Raw) != want {
		t.Errorf("Raw should hold the error, its excerpt and its note (%d lines), got:\n%s", want, fails[0].Raw)
	}
	if fails[1].Kind != KindSyntax || fails[1].Line != 9 {
		t.Errorf("second failure: %+v", fails[1])
	}
}

func countLines(s string) int {
	n := 1
	for _, c := range s {
		if c == '\n' {
			n++
		}
	}
	return n
}

func TestJudgeSQL(t *testing.T) {
	c := SQLCase{Name: "c", SQL: "SELECT f(1);", Want: "1"}
	tests := []struct {
		name string
		res  RunResult
		kind Kind
	}{
		{"pass", RunResult{Stdout: "1\n"}, ""},
		{"wrong", RunResult{Stdout: "2\n"}, KindWrongResult},
		{"segfault", RunResult{ExitCode: -1, Signal: "segmentation fault"}, KindCrash},
		{"abort (assert)", RunResult{ExitCode: -1, Signal: "aborted", Stderr: "sqlite3: func.c:250: kcookFunc: Assertion `z!=0' failed."}, KindCrash},
		{"timeout", RunResult{ExitCode: -1, TimedOut: true}, KindTimeout},
		{"cpu limit", RunResult{ExitCode: -1, Signal: "CPU time limit exceeded"}, KindTimeout},
		{"not registered", RunResult{ExitCode: 1, Stderr: "Parse error near line 1: no such function: f\n  SELECT f(1);\n         ^--- error here"}, KindRegistrationMissing},
		{"other sql error", RunResult{ExitCode: 1, Stderr: "Runtime error near line 1: out of memory"}, KindSQLError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, failed := judgeSQL(c, tt.res)
			if got := map[bool]Kind{true: f.Kind}[failed]; got != tt.kind {
				t.Errorf("kind = %q, want %q (%s)", got, tt.kind, f.Message)
			}
		})
	}
	wantErr := SQLCase{SQL: "SELECT f();", WantError: "wrong number of arguments"}
	if _, failed := judgeSQL(wantErr, RunResult{ExitCode: 1, Stderr: "Parse error: wrong number of arguments to function f()"}); failed {
		t.Error("an expected error should pass")
	}
	if f, failed := judgeSQL(wantErr, RunResult{Stdout: "1"}); !failed || f.Kind != KindWrongResult {
		t.Errorf("missing expected error should be wrong_result, got %+v", f)
	}
}
