package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(corpusDir, "sanitizer", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseSanitizerReport(t *testing.T) {
	tests := []struct {
		file                      string
		tool, summary, fn, source string
		line                      int
	}{
		{"asan_segv.txt", "AddressSanitizer", "SEGV on unknown address 0x000000000000", "segv", "/build/t.c", 4},
		{"asan_heap_overflow.txt", "AddressSanitizer", "heap-buffer-overflow on address 0x6f26dafe0018", "heap", "/build/t.c", 5},
		{"lsan_leak.txt", "LeakSanitizer", "detected memory leaks", "leak", "/build/t.c", 6},
		{"ubsan_overflow.txt", "UndefinedBehaviorSanitizer", "signed integer overflow: 2 + 2147483647 cannot be represented in type 'int'", "main", "t.c", 13},
		{"ubsan_null_kcook.txt", "UndefinedBehaviorSanitizer", "load of null pointer of type 'const unsigned char'", "kcookCharatFunc", "/w/build/sqlite3.c", 137272},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			rep, ok := ParseSanitizerReport(readFixture(t, tc.file))
			if !ok {
				t.Fatal("no report found")
			}
			if rep.Tool != tc.tool || rep.Summary != tc.summary || rep.Func != tc.fn || rep.File != tc.source || rep.Line != tc.line {
				t.Errorf("got %s / %q / %s %s:%d, want %s / %q / %s %s:%d", rep.Tool, rep.Summary, rep.Func, rep.File, rep.Line,
					tc.tool, tc.summary, tc.fn, tc.source, tc.line)
			}
			if rep.Inconclusive {
				t.Error("marked inconclusive")
			}
			if strings.Count(rep.Raw, "\n") >= 40 {
				t.Error("raw report not bounded")
			}
		})
	}
	if _, ok := ParseSanitizerReport("Error near line 3: integer overflow\nParse error: no such function: x\n"); ok {
		t.Error("SQL errors are not sanitizer reports")
	}
	if _, ok := ParseSanitizerReport(readFixture(t, "assert.txt")); ok {
		t.Error("an assert failure is not a sanitizer report")
	}
	rep, ok := ParseSanitizerReport("==1==ERROR: AddressSanitizer: hard rss limit exhausted (4096Mb vs 4100Mb)\n")
	if !ok || !rep.Inconclusive {
		t.Errorf("rss limit: %+v %v, want inconclusive", rep, ok)
	}
}

func TestJudgeSanitized(t *testing.T) {
	loc := func(file string, line int) (string, int, bool) {
		if strings.HasSuffix(file, "sqlite3.c") {
			return "src/func.c", line - 137021, true
		}
		return "", 0, false
	}
	res := RunResult{ExitCode: 1, Stderr: readFixture(t, "ubsan_null_kcook.txt")}
	f, failed, inc := judgeSanitized("kcook_charat(NULL, 1)", res, loc)
	if !failed || inc != "" || f.Kind != KindSanitizer || f.File != "src/func.c" || f.Line != 251 ||
		!strings.Contains(f.Message, "in kcookCharatFunc at src/func.c:251") {
		t.Errorf("got %v %q: %s", failed, inc, f)
	}
	if _, failed, _ := judgeSanitized("x", RunResult{ExitCode: 1, Stderr: "Error near line 1: string or blob too big"}, loc); failed {
		t.Error("SQL error judged as failure")
	}
	res = RunResult{ExitCode: -1, Signal: "aborted", Stderr: "sqlite3: /w/build/sqlite3.c:137300: kcookCharatFunc: Assertion `n>0' failed.\n"}
	f, failed, _ = judgeSanitized("x", res, loc)
	if !failed || f.Kind != KindCrash || f.File != "src/func.c" || f.Line != 279 || !strings.Contains(f.Message, "assertion failed in kcookCharatFunc") {
		t.Errorf("assert: %s", f)
	}
	f, failed, _ = judgeSanitized("x", RunResult{ExitCode: -1, TimedOut: true, Duration: 2 * time.Second}, loc)
	if !failed || f.Kind != KindTimeout {
		t.Errorf("timeout: %s", f)
	}
	_, failed, inc = judgeSanitized("x", RunResult{ExitCode: 1, Stderr: "==9==ERROR: AddressSanitizer: allocator is out of memory trying to allocate 0x10 bytes\n"}, loc)
	if failed || inc == "" {
		t.Errorf("OOM must be inconclusive, got failed=%v inc=%q", failed, inc)
	}
}
