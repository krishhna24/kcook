package bench

import (
	"testing"
)

func TestIsPrebuilt(t *testing.T) {
	pe := make([]byte, 0x80)
	pe[0], pe[1], pe[0x3c] = 'M', 'Z', 0x40
	copy(pe[0x40:], "PE\x00\x00")
	for _, c := range []struct {
		name string
		head []byte
		want bool
	}{
		{"a.bin", []byte("\x7fELF..."), true},
		{"x", []byte("!<arch>\nfoo"), true},
		{"y.dll", nil, true},
		{"z", pe, true},
		{"m.txt", []byte("MZ is a word"), false},
		{"logo.gif", []byte("GIF89a"), false},
		{"t.db", []byte("SQLite format 3\x00"), false},
	} {
		if got := isPrebuilt(c.name, c.head); got != c.want {
			t.Errorf("isPrebuilt(%s) = %v", c.name, got)
		}
	}
}

func TestClassifyFile(t *testing.T) {
	stems := map[string]bool{"fts5parse": true, "fts5parse.c": true, "rtree.c": true, "rtree": true}
	inc := map[string]string{"ext/misc/percentile.c": "../ext/misc/percentile.c"}
	for f, want := range map[string]protection{
		"configure": core, "manifest": core, "README.md": free, "AGENTS.md": free,
		"src/func.c": core, "src/shell.c.in": core, "src/test_window.c": free, "src/test1.c": free,
		"src/in-operator.md": free, "tool/lemon.c": core, "autosetup/jimsh0.c": core,
		"ext/fts5/fts5parse.y": core, "ext/rtree/rtree.c": core, "ext/fts5/tool/mkfts5c.tcl": core,
		"ext/misc/percentile.c": unlinkable, "ext/misc/csv.c": free, "test/func.test": free, "doc/jsonb.md": free,
	} {
		if got := classifyFile(f, stems, inc); got != want {
			t.Errorf("%s: %v, want %v", f, got, want)
		}
	}
}
