package validate

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/krishhna24/kcook/internal/engine"
)

var SanitizerLimits = Limits{CPU: 2 * time.Minute, FileSize: 64 << 20, NProc: 8192}

type SanitizerReport struct {
	Tool         string
	Summary      string
	Func         string
	File         string
	Line         int
	Col          int
	Raw          string
	Inconclusive bool
}

var (
	sanErrorRE = regexp.MustCompile(`(?m)^==\d+==\s*ERROR: (AddressSanitizer|LeakSanitizer|UndefinedBehaviorSanitizer|ThreadSanitizer|MemorySanitizer): (.*)$`)
	ubsanRE    = regexp.MustCompile(`(?m)^(\S+?):(\d+):(?:(\d+):)? runtime error: (.*)$`)
	sanFrameRE = regexp.MustCompile(`^\s*#\d+ 0x[0-9a-f]+ in (\S+)(?: (\S+?):(\d+)(?::(\d+))?)?(?: \(.*\))?\s*$`)
	assertRE   = regexp.MustCompile(`(?m)^.*?:? ?(\S+?):(\d+): (\S+?): Assertion (.*) failed\.$`)
)

func plumbing(fn, file string) bool {
	for _, p := range []string{"__interceptor_", "__asan_", "__ubsan_", "__lsan_", "__sanitizer", "___interceptor_", "__libc_", "_start"} {
		if strings.HasPrefix(fn, p) {
			return true
		}
	}
	switch fn {
	case "malloc", "calloc", "realloc", "free", "memcpy", "memmove", "memset", "memcmp", "strlen", "strcmp", "strncmp",
		"sqlite3MemMalloc", "sqlite3MemRealloc", "sqlite3MemFree", "mallocWithAlarm", "sqlite3Malloc", "sqlite3_malloc",
		"sqlite3_malloc64", "sqlite3Realloc", "sqlite3_realloc", "sqlite3_realloc64", "sqlite3DbMallocRaw",
		"sqlite3DbMallocRawNN", "sqlite3DbMallocZero", "dbMallocRawFinish", "sqlite3DbRealloc", "dbReallocFinish",
		"sqlite3MallocZero", "sqlite3DbStrDup", "sqlite3DbStrNDup", "sqlite3_free", "sqlite3DbFree", "sqlite3DbFreeNN":
		return true
	}
	return file == "" || strings.Contains(file, "libsanitizer") || strings.Contains(file, "compiler-rt") ||
		strings.HasPrefix(file, "/usr/") || strings.HasPrefix(file, "../sysdeps/") || strings.Contains(file, "/glibc")
}

func ParseSanitizerReport(out string) (rep SanitizerReport, ok bool) {
	errLoc := sanErrorRE.FindStringSubmatchIndex(out)
	ubLoc := ubsanRE.FindStringSubmatchIndex(out)
	var start int
	switch {
	case errLoc != nil && (ubLoc == nil || errLoc[0] < ubLoc[0]):
		start = errLoc[0]
		rep.Tool = out[errLoc[2]:errLoc[3]]
		rep.Summary = trimAt(out[errLoc[4]:errLoc[5]], " (pc ", " at pc ", " pc 0x")
		rep.Inconclusive = strings.Contains(rep.Summary, "rss limit exhausted") ||
			strings.Contains(rep.Summary, "out of memory") || strings.Contains(rep.Summary, "allocation-size-too-big") ||
			strings.Contains(rep.Summary, "requested allocation size")
	case ubLoc != nil:
		start = ubLoc[0]
		rep.Tool = "UndefinedBehaviorSanitizer"
		rep.File = out[ubLoc[2]:ubLoc[3]]
		rep.Line, _ = strconv.Atoi(out[ubLoc[4]:ubLoc[5]])
		if ubLoc[6] >= 0 {
			rep.Col, _ = strconv.Atoi(out[ubLoc[6]:ubLoc[7]])
		}
		rep.Summary = out[ubLoc[8]:ubLoc[9]]
	default:
		return SanitizerReport{}, false
	}
	lines := strings.Split(out[start:], "\n")
	if len(lines) > 40 {
		lines = lines[:40]
	}
	rep.Raw = strings.TrimRight(strings.Join(lines, "\n"), "\n")

	inStack := false
	for _, l := range lines[1:] {
		m := sanFrameRE.FindStringSubmatch(l)
		if m == nil {
			if inStack && strings.TrimSpace(l) == "" {
				break
			}
			continue
		}
		inStack = true
		fn, file := m[1], m[2]
		if rep.File != "" {
			if rep.Func == "" {
				rep.Func = fn
			}
			continue
		}
		if plumbing(fn, file) {
			continue
		}
		rep.Func, rep.File = fn, file
		rep.Line, _ = strconv.Atoi(m[3])
		if m[4] != "" {
			rep.Col, _ = strconv.Atoi(m[4])
		}
		break
	}
	return rep, true
}

func trimAt(s string, seps ...string) string {
	for _, sep := range seps {
		if i := strings.Index(s, sep); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

func assertion(out string) (file string, line int, fn string, ok bool) {
	m := assertRE.FindStringSubmatch(out)
	if m == nil {
		return "", 0, "", false
	}
	line, _ = strconv.Atoi(m[2])
	return m[1], line, m[3], true
}

type locator func(file string, line int) (string, int, bool)

func judgeSanitized(label string, res RunResult, loc locator) (f Failure, failed bool, inconclusive string) {
	f = Failure{Symbol: label}
	if res.Err != nil {
		f.Kind, f.Message = KindInfra, fmt.Sprintf("%s: %v", label, res.Err)
		return f, true, ""
	}
	out := res.Output()
	if rep, ok := ParseSanitizerReport(res.Stderr); ok {
		if rep.Inconclusive {
			return Failure{}, false, fmt.Sprintf("%s: %s: %s (resource limit, inconclusive)", label, rep.Tool, rep.Summary)
		}
		f.Kind, f.Raw = KindSanitizer, rep.Raw
		where := ""
		if rep.File != "" && rep.Line > 0 {
			f.File, f.Line, f.Col = rep.File, rep.Line, rep.Col
			if loc != nil {
				if rel, ln, ok := loc(rep.File, rep.Line); ok {
					f.File, f.Line = rel, ln
				}
			}
			where = fmt.Sprintf(" at %s:%d", f.File, f.Line)
		}
		in := ""
		if rep.Func != "" {
			in = " in " + rep.Func
		}
		f.Message = fmt.Sprintf("%s: %s: %s%s%s", label, rep.Tool, rep.Summary, in, where)
		return f, true, ""
	}
	switch {
	case res.TimedOut || res.Signal == "CPU time limit exceeded":
		f.Kind = KindTimeout
		f.Message = fmt.Sprintf("%s: no result after %s (hang?)", label, res.Duration.Round(time.Millisecond))
		f.Raw = tail(out, 20)
		return f, true, ""
	case res.Signal != "":
		f.Kind, f.Raw = KindCrash, tail(out, 20)
		f.Message = fmt.Sprintf("%s: engine killed by signal: %s", label, res.Signal)
		if file, line, fn, ok := assertion(res.Stderr); ok {
			f.File, f.Line, f.Symbol = file, line, label
			if loc != nil {
				if rel, ln, ok := loc(file, line); ok {
					f.File, f.Line = rel, ln
				}
			}
			f.Message = fmt.Sprintf("%s: assertion failed in %s at %s:%d", label, fn, f.File, f.Line)
		}
		return f, true, ""
	}
	if strings.Contains(res.Stderr, "out of memory") {
		return Failure{}, false, label + ": out of memory (inconclusive)"
	}
	return Failure{}, false, ""
}

type probeResult struct {
	ok  bool
	why string
}

var probeCache sync.Map

func probeSanitizer(ctx context.Context, runner *Runner, san engine.Sanitizer) (bool, string) {
	dir, err := os.MkdirTemp(runner.TempRoot, "kcook-sanprobe-")
	if err != nil {
		return false, "sanitizer probe: " + err.Error()
	}
	defer removeTemp(dir)
	cmds := san.SanitizerProbe(dir)
	if len(cmds) == 0 {
		return false, "engine has no sanitizer probe"
	}
	var key []string
	for _, c := range cmds {
		for _, a := range c.Argv {
			key = append(key, strings.ReplaceAll(a, dir, "$DIR"))
		}
	}
	k := strings.Join(key, "\x00")
	if v, ok := probeCache.Load(k); ok {
		r := v.(probeResult)
		return r.ok, r.why
	}
	r := probeResult{ok: true}
	for i, c := range cmds {
		lim := DefaultBuildLimits
		if i == len(cmds)-1 {
			lim = SanitizerLimits
		}
		res := runner.WithLimits(lim).Bind(nil, []string{dir}).Run(ctx, c)
		if !res.OK() {
			why := firstLine(strings.TrimSpace(res.Output()))
			if res.Err != nil {
				why = res.Err.Error()
			}
			r = probeResult{why: fmt.Sprintf("sanitizer toolchain unavailable (%s failed: %s)", c.Name, why)}
			break
		}
	}
	if ctx.Err() == nil {
		probeCache.Store(k, r)
	}
	return r.ok, r.why
}

func buildSanitized(ctx context.Context, build *Runner, san engine.Sanitizer, in Input, st *StageResult) bool {
	cmds, writable, why := san.SanitizerSteps(in.WS)
	if len(cmds) == 0 {
		st.Failures = append(st.Failures, Failure{Kind: KindInfra, Message: "sanitizer build: " + why})
		return false
	}
	for _, d := range writable {
		if err := os.MkdirAll(d, 0o755); err != nil {
			st.Failures = append(st.Failures, Failure{Kind: KindInfra, Message: "sanitizer build: " + err.Error()})
			return false
		}
	}
	start := time.Now()
	r := build.Bind(nil, writable)
	compiled := 0
	for _, c := range cmds {
		if strings.HasPrefix(c.Name, "sanitize-cc") {
			compiled++
		}
	}
	var tmp StageResult
	ok := runSteps(ctx, r, cmds, []string{in.WS.Src, in.WS.Build}, KindBuildError, &tmp)
	st.Runs = append(st.Runs, tmp.Runs...)
	st.Notes = append(st.Notes, fmt.Sprintf("sanitizer build: %s (%d of 2 objects compiled, rest from cache)",
		time.Since(start).Round(time.Millisecond), compiled))
	if !ok {
		for _, f := range tmp.Failures {
			f.Message = "sanitizer build: " + f.Message
			f.Kind = KindInfra
			st.Failures = append(st.Failures, f)
		}
	}
	return ok
}
