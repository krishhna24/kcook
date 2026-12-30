package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
)

const sqliteTarget = "3.55.0"

var (
	version = "dev"
	commit  string
	date    string
)

func buildVersion() string {
	var v strings.Builder
	v.WriteString(version)
	if commit != "" {
		v.WriteString("+" + commit[:min(12, len(commit))])
		if date != "" {
			v.WriteString(" (" + date + ")")
		}
		return v.String()
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 12 {
				v.WriteString("+" + s.Value[:12])
			}
		}
	}
	return v.String()
}

func versionCmd() *cobra.Command {
	const repo = "workspace/sqlite"
	return &cobra.Command{
		Use:     "version",
		Short:   "Print the kcook version, the Go toolchain and the SQLite target",
		Long:    "Version prints the kcook build (set with -ldflags \"-X main.version=...\"), the Go toolchain it was built with, and the SQLite release kcook targets, with the version of workspace/sqlite when it is present.",
		Example: "  kcook version",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			present := "not present"
			if b, err := os.ReadFile(filepath.Join(repo, "VERSION")); err == nil {
				present = strings.TrimSpace(string(b))
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "kcook %s\ngo: %s %s/%s\ntarget: SQLite %s built-in functions (%s: %s)\n",
				buildVersion(), runtime.Version(), runtime.GOOS, runtime.GOARCH, sqliteTarget, repo, present)
			return err
		},
	}
}
