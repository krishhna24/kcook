package csrc

import (
	"slices"
	"testing"
)

func TestIdentBytes(t *testing.T) {
	tests := []struct {
		c           byte
		start, body bool
	}{
		{'a', true, true},
		{'z', true, true},
		{'A', true, true},
		{'Z', true, true},
		{'_', true, true},
		{'0', false, true},
		{'9', false, true},
		{'$', false, false},
		{' ', false, false},
		{'-', false, false},
		{0x80, false, false},
		{0xff, false, false},
	}
	for _, tt := range tests {
		if got := IsIdentStart(tt.c); got != tt.start {
			t.Errorf("IsIdentStart(%q) = %v, want %v", tt.c, got, tt.start)
		}
		if got := IsIdentByte(tt.c); got != tt.body {
			t.Errorf("IsIdentByte(%q) = %v, want %v", tt.c, got, tt.body)
		}
	}
}

func TestIsIdent(t *testing.T) {
	tests := []struct {
		s    string
		want bool
	}{
		{"", false},
		{"x", true},
		{"_", true},
		{"sqlite3VdbeExec", true},
		{"SQLITE_OMIT_WAL", true},
		{"a1_b2", true},
		{"1abc", false},
		{"a-b", false},
		{"a b", false},
		{"défini", false},
		{"x$", false},
	}
	for _, tt := range tests {
		if got := IsIdent(tt.s); got != tt.want {
			t.Errorf("IsIdent(%q) = %v, want %v", tt.s, got, tt.want)
		}
	}
}

func TestSplitLines(t *testing.T) {
	tests := []struct {
		src  string
		want []string
	}{
		{"", nil},
		{"\n", []string{""}},
		{"a", []string{"a"}},
		{"a\n", []string{"a"}},
		{"a\nb", []string{"a", "b"}},
		{"a\nb\n", []string{"a", "b"}},
		{"a\n\n", []string{"a", ""}},
		{"a\r\nb\r\n", []string{"a\r", "b\r"}},
	}
	for _, tt := range tests {
		if got := SplitLines([]byte(tt.src)); !slices.Equal(got, tt.want) {
			t.Errorf("SplitLines(%q) = %q, want %q", tt.src, got, tt.want)
		}
	}
}

func TestLineOf(t *testing.T) {
	src := []byte("ab\ncd\n\nef")
	tests := []struct {
		off, want int
	}{
		{0, 1},
		{2, 1},
		{3, 2},
		{5, 2},
		{6, 3},
		{7, 4},
		{len(src), 4},
	}
	for _, tt := range tests {
		if got := LineOf(src, tt.off); got != tt.want {
			t.Errorf("LineOf(src, %d) = %d, want %d", tt.off, got, tt.want)
		}
	}
}
