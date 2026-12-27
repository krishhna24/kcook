//go:build linux

package validate

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

const (
	rlimitsSupported = true
	rlimitNPROC      = 6
)

func init() {
	if spec, ok := os.LookupEnv(rlimitEnv); ok {
		rlimitExec(spec, os.Args[1:])
	}
}

var rlimitResources = map[string]int{
	"cpu":   syscall.RLIMIT_CPU,
	"as":    syscall.RLIMIT_AS,
	"fsize": syscall.RLIMIT_FSIZE,
	"nproc": rlimitNPROC,
	"core":  syscall.RLIMIT_CORE,
}

func rlimitExec(spec string, argv []string) {
	fail := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, rlimitMarker+": "+format+"\n", a...)
		os.Exit(127)
	}
	if err := os.Unsetenv(rlimitEnv); err != nil {
		fail("unsetenv: %v", err)
	}
	for kv := range strings.SplitSeq(spec, ",") {
		k, v, _ := strings.Cut(kv, "=")
		res, ok := rlimitResources[k]
		n, err := strconv.ParseUint(v, 10, 64)
		if !ok || err != nil {
			fail("bad limit %q", kv)
		}
		var cur syscall.Rlimit
		if err := syscall.Getrlimit(res, &cur); err != nil {
			fail("getrlimit %s: %v", k, err)
		}
		lim := syscall.Rlimit{Cur: min(n, cur.Max), Max: min(n, cur.Max)}
		if k == "cpu" {
			lim.Max = min(n+1, cur.Max)
		}
		if err := syscall.Setrlimit(res, &lim); err != nil {
			fail("setrlimit %s=%d: %v", k, n, err)
		}
	}
	if len(argv) == 0 {
		fail("no command")
	}
	path := argv[0]
	if !strings.Contains(path, "/") {
		p, err := exec.LookPath(path)
		if err != nil {
			fail("%v", err)
		}
		path = p
	}
	err := syscall.Exec(path, argv, os.Environ())
	fail("exec %s: %v", path, err)
}
