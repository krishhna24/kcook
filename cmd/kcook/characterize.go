package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/krishhna24/kcook/internal/characterize"
)

func characterizeCmd(dbPath *string) *cobra.Command {
	var (
		taskPath string
		asJSON   bool
		outDir   string
		cf       charFlags
	)
	cmd := &cobra.Command{
		Use:   "characterize --task FILE",
		Short: "Characterize a requested function: related built-ins, ranked context, guards, templates",
		Long: `Characterize reads a task.yaml and the index stored by 'kcook index', and
writes a Markdown (or --json) report: related built-ins, a pruned and
budgeted context bundle, target files and guards, and shared statement
templates. With mask: in the task it also reports context recall against
the masked function's real dependencies. No LLM is called.

Rankers: "view" (default) = predicted-callee view + score-weighted,
cost-aware ranking; "default" = RefCount/Dist (the M2 spec baseline);
"distance" = fixed k-hop, closest first. --diverse picks siblings for
arity/shape coverage. testdata/characterize/recall.md compares them.
kcook plan and kcook run take the same flags with the same defaults.`,
		Example: `  kcook index workspace/sqlite
  kcook characterize --task testdata/tasks/yearweek.yaml
  kcook characterize --task testdata/tasks/instr.yaml --json --out .kcook/characterize`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			if taskPath == "" {
				return errors.New("--task is required (for example --task testdata/tasks/yearweek.yaml)")
			}
			task, err := characterize.LoadTask(taskPath)
			if err != nil {
				return err
			}
			opts, err := cf.options()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			s, l, err := openIndex(ctx, *dbPath)
			if err != nil {
				return err
			}
			defer closeInto(&err, s)
			if l.Engine != task.Engine {
				return fmt.Errorf("task is for engine %q but the stored index is %q", task.Engine, l.Engine)
			}
			rep, err := characterize.Characterize(ctx, characterize.Input{
				Request:       task.Request(),
				Index:         l.Index,
				Registrations: l.Registrations,
				Source:        characterize.NewDirSource(l.Index.Root),
				Options:       opts,
			})
			if err != nil {
				return err
			}

			var buf bytes.Buffer
			ext := ".md"
			if asJSON {
				ext = ".json"
				err = characterize.WriteJSON(&buf, rep)
			} else {
				err = characterize.WriteMarkdown(&buf, rep)
			}
			if err != nil {
				return err
			}
			if outDir == "" {
				_, err = cmd.OutOrStdout().Write(buf.Bytes())
				return err
			}
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				return err
			}
			path := filepath.Join(outDir, task.Name+ext)
			if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "wrote %s (%d related, %d context items, %d tokens, %d templates)\n",
				path, len(rep.Related), len(rep.Context.Items), rep.Context.Tokens, len(rep.Templates))
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&taskPath, "task", "", "task.yaml to characterize (required)")
	cf.register(f)
	f.BoolVar(&asJSON, "json", false, "write JSON instead of Markdown")
	f.StringVar(&outDir, "out", "", "write <name>.md/.json into this directory instead of stdout")
	return cmd
}
