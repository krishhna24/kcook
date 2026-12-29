package agent

import (
	"strings"
	"testing"

	"github.com/krishhna24/kcook/internal/bench"
)

func TestSpecFromBenchNamesEveryMaskedFunction(t *testing.T) {
	task := bench.Task{
		ID: "masked-concat", Kind: bench.KindMasked, SQLName: "concat", Category: "string",
		Registration: []string{"FUNCTION(concat, -3, 0, 0, concatFunc ),", "FUNCTION(concat_ws, -4, 0, 0, concatwsFunc ),"},
		Mask:         &bench.MaskSpec{File: "src/func.c", Registrations: []string{"concat", "concat_ws"}},
	}
	sp, _ := specFromBench(task, 2)
	if !strings.Contains(sp.Description, strings.TrimSpace(bench.Spec(task))) {
		t.Fatalf("kcook's task statement differs from the baselines':\n%s", sp.Description)
	}
	if !strings.Contains(sp.Description, "concat_ws") {
		t.Fatalf("concat_ws missing from %q", sp.Description)
	}
}
